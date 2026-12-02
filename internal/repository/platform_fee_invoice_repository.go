package repository

// Vòng đời hoá đơn phí sàn và các truy vấn theo lô của job: hết hạn hoá đơn chờ, chọn hoá đơn cho job đối chiếu
// ngân hàng (xoay vòng), duyệt đăng ký theo trang (keyset), và các khoản chuyển cần admin đối soát.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// PlatformInvoiceTTL — hoá đơn chờ trả được trong chừng này kể từ lúc tạo.
const PlatformInvoiceTTL = 30 * 24 * time.Hour

// platformInvoiceExpirySQL — hạn trả của hoá đơn (dòng cũ chưa có expires_at: created_at + 30 ngày).
const platformInvoiceExpirySQL = "COALESCE(expires_at, created_at + interval '30 days')"

// ExpireOverdueInvoices huỷ (lý do EXPIRED) mọi hoá đơn chờ đã quá hạn trả; cancelled_at = hạn trả của hoá đơn.
func (r *PlatformFeeRepository) ExpireOverdueInvoices(ctx context.Context, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).Model(&model.PlatformFeeInvoice{}).
		Where("status = ? AND "+platformInvoiceExpirySQL+" <= ?", model.PlatformInvoicePending, now).
		Updates(map[string]any{"status": model.PlatformInvoiceCancelled, "cancel_reason": model.PlatformInvoiceCancelExpired,
			"cancelled_at": gorm.Expr(platformInvoiceExpirySQL)})
	return res.RowsAffected, res.Error
}

// ListSweepInvoices: hoá đơn cho một lượt đối chiếu ngân hàng — mọi hoá đơn chờ còn hạn trả, cộng hoá đơn bị huỷ từ
// sau reviewSince (tiền có thể vẫn tới theo mã cũ: phải được ghi vào hàng đối soát, không bỏ qua) và hoá đơn trả từ sau
// reviewSince (khoản chuyển thêm theo cùng mã cũng vào đối soát). Xoay vòng: hoá
// đơn chưa kiểm / kiểm lâu nhất trước, cùng mức thì mới nhất trước, nên không hoá đơn nào bị bỏ đói khi vượt limit.
func (r *PlatformFeeRepository) ListSweepInvoices(ctx context.Context, now, reviewSince time.Time, limit int) ([]model.PlatformFeeInvoice, error) {
	var out []model.PlatformFeeInvoice
	err := r.db.WithContext(ctx).
		Where("(status = ? AND "+platformInvoiceExpirySQL+" > ?) OR (status = ? AND cancelled_at > ?) OR (status = ? AND paid_at > ?)",
			model.PlatformInvoicePending, now, model.PlatformInvoiceCancelled, reviewSince, model.PlatformInvoicePaid, reviewSince).
		Order("last_checked_at ASC NULLS FIRST").Order("created_at DESC").Limit(limit).Find(&out).Error
	return out, err
}

// MarkInvoiceChecked ghi lần đối chiếu gần nhất của hoá đơn.
func (r *PlatformFeeRepository) MarkInvoiceChecked(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.PlatformFeeInvoice{}).Where("id = ?", id).Update("last_checked_at", at).Error
}

// CancelPendingInvoicesTx huỷ hoá đơn chờ khớp điều kiện where (kèm args) với lý do reason, trong transaction tx.
func CancelPendingInvoicesTx(tx *gorm.DB, reason string, at time.Time, where string, args ...any) error {
	return tx.Model(&model.PlatformFeeInvoice{}).Where("status = ?", model.PlatformInvoicePending).Where(where, args...).
		Updates(map[string]any{"status": model.PlatformInvoiceCancelled, "cancel_reason": reason, "cancelled_at": at}).Error
}

// SubscriptionCursor — vị trí keyset (paid_until, id) khi duyệt đăng ký theo trang.
type SubscriptionCursor struct {
	PaidUntil time.Time
	ID        uuid.UUID
}

func (r *PlatformFeeRepository) subscriptionPage(ctx context.Context, after *SubscriptionCursor, limit int, where string, args ...any) ([]model.PlatformSubscription, error) {
	q := r.db.WithContext(ctx).Preload("Tier", func(db *gorm.DB) *gorm.DB { return db.Unscoped() }).Where(where, args...)
	if after != nil {
		q = q.Where("(paid_until, id) > (?, ?)", after.PaidUntil, after.ID)
	}
	var out []model.PlatformSubscription
	err := q.Order("paid_until ASC").Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListExpiringSubscriptions: một trang đăng ký sắp hết hạn (now < paid_until <= horizon), theo (paid_until, id).
func (r *PlatformFeeRepository) ListExpiringSubscriptions(ctx context.Context, now, horizon time.Time, after *SubscriptionCursor, limit int) ([]model.PlatformSubscription, error) {
	return r.subscriptionPage(ctx, after, limit, "paid_until > ? AND paid_until <= ?", now, horizon)
}

// ListExpiredUnprocessed: một trang đăng ký đã hết hạn nhưng job chưa xử lý xong (chưa ghi LOCKED, hoặc chưa báo khoá
// cho hạn hiện tại).
func (r *PlatformFeeRepository) ListExpiredUnprocessed(ctx context.Context, now time.Time, after *SubscriptionCursor, limit int) ([]model.PlatformSubscription, error) {
	return r.subscriptionPage(ctx, after, limit, `paid_until <= ? AND (status <> ? OR notice_level IS NULL OR notice_level <> 0
		OR notice_paid_until IS NULL OR notice_paid_until <> paid_until)`, now, model.PlatformSubscriptionLocked)
}

// ===== Khoản chuyển cần đối soát =====

// CreatePaymentReview ghi một khoản chuyển cần đối soát; giao dịch đã có mục thì bỏ qua (created=false).
func (r *PlatformFeeRepository) CreatePaymentReview(ctx context.Context, rv *model.PlatformFeePaymentReview) (bool, error) {
	res := r.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "bank_transaction_id"}}, DoNothing: true}).Create(rv)
	return res.RowsAffected > 0, res.Error
}

// PaymentReviewExists: giao dịch đã có mục đối soát.
func (r *PlatformFeeRepository) PaymentReviewExists(ctx context.Context, bankTxnID string) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.PlatformFeePaymentReview{}).Where("bank_transaction_id = ?", bankTxnID).Count(&n).Error
	return n > 0, err
}

func (r *PlatformFeeRepository) GetPaymentReview(ctx context.Context, id uuid.UUID) (*model.PlatformFeePaymentReview, error) {
	var rv model.PlatformFeePaymentReview
	err := r.db.WithContext(ctx).First(&rv, "id = ?", id).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	return &rv, err
}

// ListPaymentReviews — admin: mục đối soát (status "" = mọi trạng thái), mới nhất trước.
func (r *PlatformFeeRepository) ListPaymentReviews(ctx context.Context, status string, page, pageSize int) ([]model.PlatformFeePaymentReview, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.PlatformFeePaymentReview{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []model.PlatformFeePaymentReview
	err := q.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&out).Error
	return out, total, err
}

// SystemAdminUserIDs: user đang giữ vai hệ thống SYSTEM_ADMIN, để báo khoản chuyển cần đối soát.
func (r *PlatformFeeRepository) SystemAdminUserIDs(ctx context.Context) ([]uuid.UUID, error) {
	var rows []uuidScanRow
	err := r.db.WithContext(ctx).Raw(`SELECT DISTINCT usr.user_id AS id FROM user_system_roles usr
		JOIN system_roles sr ON sr.id = usr.system_role_id
		JOIN users u ON u.id = usr.user_id AND u.deleted_at IS NULL
		WHERE usr.status = 'active' AND usr.deleted_at IS NULL AND sr.name = 'SYSTEM_ADMIN'`).Scan(&rows).Error
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if row.ID != nil {
			ids = append(ids, *row.ID)
		}
	}
	return ids, err
}

// InvoicesWithOpenReview: trong các hoá đơn cho trước, hoá đơn nào còn khoản chuyển chờ admin đối soát.
func (r *PlatformFeeRepository) InvoicesWithOpenReview(ctx context.Context, invoiceIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(invoiceIDs) == 0 {
		return out, nil
	}
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.PlatformFeePaymentReview{}).
		Where("invoice_id IN ? AND status = ?", invoiceIDs, model.PlatformPaymentReviewOpen).
		Distinct().Pluck("invoice_id", &ids).Error
	for _, id := range ids {
		out[id] = true
	}
	return out, err
}
