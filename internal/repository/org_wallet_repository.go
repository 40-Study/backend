package repository

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// org_wallet_repository.go (ORG-3.1, ORG-3.2): sổ cái ví tổ chức. Chỉ có hai đường ghi, đều chỉ INSERT và idempotent theo
// (order_item_id, type): CreditOrderSales khi đơn hoàn tất, DebitOrderRefund khi đơn bị hoàn. Cả hai nhận *gorm.DB của
// transaction đang mở (NewOrgWalletRepository(txDB)) để cùng nguyên tử với việc đổi trạng thái đơn.

type OrgWalletRepository struct {
	db *gorm.DB
}

func NewOrgWalletRepository(db *gorm.DB) *OrgWalletRepository {
	return &OrgWalletRepository{db: db}
}

// ensureOrgWalletsSQL: tạo ví cho các tổ chức có khoá trong đơn (tham số: id đơn).
const ensureOrgWalletsSQL = `INSERT INTO org_wallets (id, organization_id, currency, created_at)
	SELECT DISTINCT ON (c.organization_id) gen_random_uuid(), c.organization_id, 'VND', now()
	FROM order_items oi JOIN courses c ON c.id = oi.course_id
	WHERE oi.order_id = ? AND c.organization_id IS NOT NULL AND oi.final_price > 0
	ON CONFLICT (organization_id) DO NOTHING`

// creditOrgSalesSQL: mỗi item của đơn `completed` thuộc khoá của tổ chức ghi một dòng sale = giá thực trả − phần phí nền
// tảng đã chốt (cùng phép chia với thu nhập giảng viên, orgItemFeeShareSQL). Tham số: id đơn (trong phép chia phí), id đơn, danh sách trạng thái đơn được ghi.
const creditOrgSalesSQL = `INSERT INTO org_wallet_transactions
		(id, wallet_id, organization_id, order_id, order_item_id, course_id, type, gross_amount, platform_fee, amount, currency, occurred_at, created_at)
	SELECT gen_random_uuid(), w.id, c.organization_id, o.id, oi.id, c.id, 'sale',
		oi.final_price, item_fee.fee_share, oi.final_price - item_fee.fee_share,
		COALESCE(NULLIF(o.currency, ''), 'VND'), COALESCE(o.paid_at, o.created_at), now()
	FROM order_items oi
	JOIN orders o ON o.id = oi.order_id
	JOIN courses c ON c.id = oi.course_id AND c.organization_id IS NOT NULL
	JOIN ` + orgItemFeeShareSQL + ` ON item_fee.id = oi.id
	JOIN org_wallets w ON w.organization_id = c.organization_id
	WHERE o.id = ? AND o.status IN ? AND oi.final_price > 0
	ON CONFLICT (order_item_id, type) DO NOTHING`

// debitOrgRefundSQL: đảo dấu đúng các dòng sale đã ghi của đơn (không tính lại phí, nên hoàn đúng số đã ghi có). Đơn không
// có dòng sale (không có khoá của tổ chức, hoặc hoàn tất trước khi có ví tổ chức) thì không ghi gì. Tham số: thời điểm hoàn, id đơn.
const debitOrgRefundSQL = `INSERT INTO org_wallet_transactions
		(id, wallet_id, organization_id, order_id, order_item_id, course_id, type, gross_amount, platform_fee, amount, currency, occurred_at, created_at)
	SELECT gen_random_uuid(), t.wallet_id, t.organization_id, t.order_id, t.order_item_id, t.course_id, 'refund',
		-t.gross_amount, -t.platform_fee, -t.amount, t.currency, ?, now()
	FROM org_wallet_transactions t
	WHERE t.order_id = ? AND t.type = 'sale'
	ON CONFLICT (order_item_id, type) DO NOTHING`

// CreditOrderSales ghi có ví tổ chức cho các khoá của tổ chức trong đơn vừa hoàn tất; trả số dòng mới. Gọi lại với cùng
// đơn không ghi thêm gì.
func (r *OrgWalletRepository) CreditOrderSales(ctx context.Context, orderID uuid.UUID) (int64, error) {
	db := r.db.WithContext(ctx)
	if err := db.Exec(ensureOrgWalletsSQL, orderID).Error; err != nil {
		return 0, err
	}
	res := db.Exec(creditOrgSalesSQL, orderID, orderID, []string{"completed"})
	return res.RowsAffected, res.Error
}

// DebitOrderRefund ghi bút toán âm đối ứng cho các dòng sale của đơn vừa bị hoàn; trả số dòng mới.
func (r *OrgWalletRepository) DebitOrderRefund(ctx context.Context, orderID uuid.UUID, refundedAt time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Exec(debitOrgRefundSQL, refundedAt, orderID)
	return res.RowsAffected, res.Error
}

// OrgWalletSummary: số dư và tổng hợp, luôn tính từ sổ cái.
type OrgWalletSummary struct {
	Balance       decimal.Decimal
	TotalSales    decimal.Decimal
	TotalRefunded decimal.Decimal
	EntryCount    int64
}

func (r *OrgWalletRepository) GetSummary(ctx context.Context, orgID uuid.UUID) (OrgWalletSummary, error) {
	var s OrgWalletSummary
	err := r.db.WithContext(ctx).Model(&model.OrgWalletTransaction{}).
		Where("organization_id = ?", orgID).
		Select(`COALESCE(SUM(amount), 0) AS balance,
			COALESCE(SUM(amount) FILTER (WHERE type = 'sale'), 0) AS total_sales,
			COALESCE(-SUM(amount) FILTER (WHERE type = 'refund'), 0) AS total_refunded,
			COUNT(*) AS entry_count`).
		Scan(&s).Error
	return s, err
}

// OrgWalletTransactionRow: một bút toán kèm mã đơn và tên khoá để hiển thị.
type OrgWalletTransactionRow struct {
	model.OrgWalletTransaction
	OrderNumber string
	CourseName  string
}

// ListTransactions trả một trang bút toán, mới nhất trước, và tổng số bút toán.
func (r *OrgWalletRepository) ListTransactions(ctx context.Context, orgID uuid.UUID, page, limit int) ([]OrgWalletTransactionRow, int64, error) {
	db := r.db.WithContext(ctx)
	var total int64
	if err := db.Model(&model.OrgWalletTransaction{}).Where("organization_id = ?", orgID).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []OrgWalletTransactionRow
	err := db.Table("org_wallet_transactions t").
		Select("t.*, o.order_number AS order_number, c.title AS course_name").
		Joins("LEFT JOIN orders o ON o.id = t.order_id").
		Joins("LEFT JOIN courses c ON c.id = t.course_id").
		Where("t.organization_id = ?", orgID).
		Order("t.occurred_at DESC, t.id DESC").
		Offset((page - 1) * limit).Limit(limit).
		Scan(&rows).Error
	return rows, total, err
}

// ErrOrgWalletHasLedger: tổ chức đã có bút toán ví, không được xoá cứng (sổ tiền phải còn nguyên và còn gắn với tổ chức).
var ErrOrgWalletHasLedger = errors.New("organization has wallet ledger entries")

// HasLedger cho biết tổ chức đã có bút toán nào chưa. Gọi trên repo dựng từ transaction đang mở khi cần cùng nguyên tử.
func (r *OrgWalletRepository) HasLedger(ctx context.Context, orgID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.OrgWalletTransaction{}).Where("organization_id = ?", orgID).Limit(1).Count(&n).Error
	return n > 0, err
}

// OrgWalletBackfillReport: kết quả BackfillOrgWalletLedger.
type OrgWalletBackfillReport struct {
	Orders           int   // đơn có item chưa vào sổ
	SaleEntries      int64 // dòng sale mới
	RefundEntries    int64 // dòng refund mới
	AffectedTeachers int   // giảng viên có doanh thu chuyển sang ví tổ chức
	OverdrawnTeacher int   // trong số đó, số người đã rút nhiều hơn thu nhập còn lại (chỉ cảnh báo, không đụng yêu cầu rút)
}

// orgItemsToBackfillSQL: item của đơn đã thanh toán thuộc khoá của tổ chức mà chưa có dòng sale.
const orgItemsToBackfillSQL = `FROM order_items oi
	JOIN orders o ON o.id = oi.order_id AND o.status IN ('completed', 'refunded')
	JOIN courses c ON c.id = oi.course_id AND c.organization_id IS NOT NULL
	WHERE oi.final_price > 0
		AND NOT EXISTS (SELECT 1 FROM org_wallet_transactions t WHERE t.order_item_id = oi.id AND t.type = 'sale')`

// BackfillOrgWalletLedger ghi bù sổ ví tổ chức cho đơn đã thanh toán (completed, refunded) của khoá tổ chức bán trước khi có ví:
// các đơn đó đã bị loại khỏi thu nhập giảng viên nên nếu không ghi bù thì doanh thu không ở ví nào. Cùng phép chia phí và cùng
// ràng buộc duy nhất (order_item_id, type) nên chạy lại không ghi thêm. Trước khi ghi, cảnh báo (log) từng giảng viên đã rút
// (hoặc đang giữ chỗ rút) nhiều hơn thu nhập còn lại sau khi doanh thu tổ chức rời khỏi ví của họ; KHÔNG đụng yêu cầu rút.
func BackfillOrgWalletLedger(ctx context.Context, db *gorm.DB) (OrgWalletBackfillReport, error) {
	var rep OrgWalletBackfillReport
	db = db.WithContext(ctx)

	var orderIDs []uuid.UUID
	if err := db.Raw(`SELECT DISTINCT o.id ` + orgItemsToBackfillSQL).Scan(&orderIDs).Error; err != nil {
		return rep, err
	}
	rep.Orders = len(orderIDs)
	if rep.Orders == 0 {
		return rep, nil
	}

	var teacherIDs []uuid.UUID
	if err := db.Raw(`SELECT DISTINCT c.instructor_id ` + orgItemsToBackfillSQL).Scan(&teacherIDs).Error; err != nil {
		return rep, err
	}
	rep.AffectedTeachers = len(teacherIDs)
	wallet := NewWalletRepository(db)
	for _, tid := range teacherIDs {
		earnings, err := wallet.GetTeacherEarnings(tid)
		if err != nil {
			return rep, err
		}
		payouts, err := wallet.GetTeacherPayoutSums(tid)
		if err != nil {
			return rep, err
		}
		if payouts.Reserved().GreaterThan(earnings.TotalEarnings) {
			rep.OverdrawnTeacher++
			log.Printf("[ORG-WALLET] giảng viên %s đã rút/giữ chỗ rút %s nhưng thu nhập còn lại chỉ %s sau khi doanh thu khoá của tổ chức chuyển sang ví tổ chức; không đụng yêu cầu rút, cần đối soát tay",
				tid, payouts.Reserved(), earnings.TotalEarnings)
		}
	}

	for _, orderID := range orderIDs {
		err := db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(ensureOrgWalletsSQL, orderID).Error; err != nil {
				return err
			}
			sale := tx.Exec(creditOrgSalesSQL, orderID, orderID, []string{"completed", "refunded"})
			if sale.Error != nil {
				return sale.Error
			}
			rep.SaleEntries += sale.RowsAffected
			var st struct {
				Status     string
				RefundedAt *time.Time
			}
			if err := tx.Raw(`SELECT status, refunded_at FROM orders WHERE id = ?`, orderID).Scan(&st).Error; err != nil {
				return err
			}
			if st.Status != "refunded" {
				return nil
			}
			when := time.Now()
			if st.RefundedAt != nil {
				when = *st.RefundedAt
			}
			refund := tx.Exec(debitOrgRefundSQL, when, orderID)
			rep.RefundEntries += refund.RowsAffected
			return refund.Error
		})
		if err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// orgRevenueFeeShareSQL: phép chia phí cho mọi item của các đơn completed tạo trong kỳ (tham số: from, to).
const orgRevenueFeeShareSQL = itemFeeShareHeadSQL + `
				AND o.status = 'completed' AND o.created_at BETWEEN ? AND ?` + itemFeeShareTailSQL

// OrgShareBetween: tổng phần sau phí của các item khoá thuộc tổ chức trong đơn completed tạo từ `from` đến `to` (cùng kỳ với
// báo cáo doanh thu admin). Khoá của tổ chức = còn organization_id HOẶC item đã có dòng sale trong sổ (xoá cứng tổ chức làm
// organization_id về NULL nhưng doanh thu vẫn là của tổ chức).
func OrgShareBetween(ctx context.Context, db *gorm.DB, from, to time.Time) (decimal.Decimal, error) {
	var total decimal.Decimal
	err := db.WithContext(ctx).Raw(`SELECT COALESCE(SUM(oi.final_price - item_fee.fee_share), 0)
		FROM order_items oi
		JOIN orders o ON o.id = oi.order_id AND o.status = 'completed' AND o.created_at BETWEEN ? AND ?
		JOIN courses c ON c.id = oi.course_id
		JOIN `+orgRevenueFeeShareSQL+` ON item_fee.id = oi.id
		WHERE c.organization_id IS NOT NULL
			OR EXISTS (SELECT 1 FROM org_wallet_transactions t WHERE t.order_item_id = oi.id AND t.type = 'sale')`,
		from, to, from, to).Scan(&total).Error
	return total, err
}
