package repository

import (
	"context"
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
// tảng đã chốt (cùng phép chia với thu nhập giảng viên, orgItemFeeShareSQL). Tham số: id đơn (trong phép chia phí), id đơn.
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
	WHERE o.id = ? AND o.status = 'completed' AND oi.final_price > 0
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
	res := db.Exec(creditOrgSalesSQL, orderID, orderID)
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
