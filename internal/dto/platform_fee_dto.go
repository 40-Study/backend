package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ===== Phí sàn theo kỳ (model/platform_fee.go) =====

// PlatformFeeTierRequest — admin tạo/sửa mức phí. Giá là số tiền VND (decimal, tối đa 2 chữ số thập phân).
type PlatformFeeTierRequest struct {
	Target         string          `json:"target" validate:"required,oneof=TEACHER ORG"`
	Name           string          `json:"name" validate:"required,min=2,max=100"`
	Scale          string          `json:"scale" validate:"required,min=2,max=255"`
	Description    *string         `json:"description" validate:"omitempty,max=2000"`
	MonthlyPrice   decimal.Decimal `json:"monthly_price"`
	QuarterlyPrice decimal.Decimal `json:"quarterly_price"`
	YearlyPrice    decimal.Decimal `json:"yearly_price"`
	IsActive       *bool           `json:"is_active"`
}

// PlatformFeePeriodOption — giá một kỳ của mức phí, kèm số tiền tiết kiệm so với trả theo tháng.
type PlatformFeePeriodOption struct {
	Period            string          `json:"period"`
	Months            int             `json:"months"`
	Amount            decimal.Decimal `json:"amount"`
	MonthlyEquivalent decimal.Decimal `json:"monthly_equivalent"`
	Saving            decimal.Decimal `json:"saving"`
}

type PlatformFeeTierResponse struct {
	ID             uuid.UUID                 `json:"id"`
	Target         string                    `json:"target"`
	Name           string                    `json:"name"`
	Scale          string                    `json:"scale"`
	Description    *string                   `json:"description,omitempty"`
	MonthlyPrice   decimal.Decimal           `json:"monthly_price"`
	QuarterlyPrice decimal.Decimal           `json:"quarterly_price"`
	YearlyPrice    decimal.Decimal           `json:"yearly_price"`
	IsActive       bool                      `json:"is_active"`
	Options        []PlatformFeePeriodOption `json:"options"`
	// SubscriptionCount: số đối tác đang được gán mức này. Chỉ danh sách admin điền (con trỏ + omitempty: phản hồi cho đối tác không có trường này).
	SubscriptionCount *int64    `json:"subscription_count,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// PlatformFeeAssignRequest — admin gán (hoặc đổi) mức phí cho một giảng viên / tổ chức.
// PaidUntil (RFC3339) chỉ dùng khi gán LẦN ĐẦU: hạn đóng kỳ đầu, mặc định bây giờ + 30 ngày (đủ thời gian báo trước
// 30 ngày đã chốt). Đổi mức cho đối tác đã có đăng ký không đổi hạn đã trả, trừ khi admin gửi paid_until.
type PlatformFeeAssignRequest struct {
	OwnerType string     `json:"owner_type" validate:"required,oneof=TEACHER ORG"`
	OwnerID   uuid.UUID  `json:"owner_id" validate:"required"`
	TierID    uuid.UUID  `json:"tier_id" validate:"required"`
	Period    string     `json:"period" validate:"omitempty,oneof=MONTHLY QUARTERLY YEARLY"`
	PaidUntil *time.Time `json:"paid_until"`
	// ForceShortNotice: cho phép hạn đóng phí còn dưới 30 ngày (mặc định bị từ chối vì luật báo trước 30 ngày). Được
	// ghi nhật ký quản trị.
	ForceShortNotice bool `json:"force_short_notice"`
}

type PlatformSubscriptionResponse struct {
	ID        uuid.UUID                `json:"id"`
	OwnerType string                   `json:"owner_type"`
	OwnerID   uuid.UUID                `json:"owner_id"`
	OwnerName string                   `json:"owner_name"`
	Tier      *PlatformFeeTierResponse `json:"tier,omitempty"`
	Period    string                   `json:"period"`
	Status    string                   `json:"status"`
	// Locked: tính tại thời điểm trả lời (paid_until <= now), không chờ job kỳ.
	Locked    bool       `json:"locked"`
	PaidUntil time.Time  `json:"paid_until"`
	DaysLeft  int        `json:"days_left"`
	LockedAt  *time.Time `json:"locked_at,omitempty"`
	// PendingInvoices: số hoá đơn đang chờ thanh toán.
	PendingInvoices int64     `json:"pending_invoices"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type PlatformSubscriptionListResponse struct {
	Items    []PlatformSubscriptionResponse `json:"items"`
	Total    int64                          `json:"total"`
	Page     int                            `json:"page"`
	PageSize int                            `json:"page_size"`
}

// PlatformFeeMyResponse — GET /platform-fee/me cho giảng viên / chủ trung tâm. Enforced=false: chưa được gán mức phí,
// không phải đóng và không bị khoá.
type PlatformFeeMyResponse struct {
	OwnerType    string                        `json:"owner_type"`
	OwnerID      uuid.UUID                     `json:"owner_id"`
	OwnerName    string                        `json:"owner_name"`
	Enforced     bool                          `json:"enforced"`
	Subscription *PlatformSubscriptionResponse `json:"subscription,omitempty"`
}

type PlatformFeeCreateInvoiceRequest struct {
	Period string `json:"period" validate:"required,oneof=MONTHLY QUARTERLY YEARLY"`
}

type PlatformFeeInvoiceResponse struct {
	ID               uuid.UUID         `json:"id"`
	SubscriptionID   uuid.UUID         `json:"subscription_id"`
	OwnerType        string            `json:"owner_type"`
	OwnerID          uuid.UUID         `json:"owner_id"`
	// OwnerName: tên giảng viên / trung tâm; chỉ có ở danh sách hoá đơn của quản trị viên (đối tác tự xem thì đã biết).
	OwnerName string `json:"owner_name,omitempty"`
	TierID    uuid.UUID `json:"tier_id"`
	TierName         string            `json:"tier_name"`
	Period           string            `json:"period"`
	Months           int               `json:"months"`
	Amount           decimal.Decimal   `json:"amount"`
	Currency         string            `json:"currency"`
	Status           string            `json:"status"`
	PaymentCode      string            `json:"payment_code"`
	BankTransferInfo *BankTransferInfo `json:"bank_transfer_info,omitempty"`
	CreatedAt        time.Time         `json:"created_at"`
	PaidAt           *time.Time        `json:"paid_at,omitempty"`
	PeriodStart      *time.Time        `json:"period_start,omitempty"`
	PeriodEnd        *time.Time        `json:"period_end,omitempty"`
	// PaidUntil: hạn của đăng ký sau lần trả này (chỉ có ở kết quả kiểm tra thanh toán vừa hoàn tất).
	PaidUntil *time.Time `json:"paid_until,omitempty"`
	// ExpiresAt: sau mốc này hoá đơn chờ không còn trả được (bị huỷ, lý do EXPIRED).
	ExpiresAt    time.Time  `json:"expires_at"`
	CancelledAt  *time.Time `json:"cancelled_at,omitempty"`
	CancelReason *string    `json:"cancel_reason,omitempty"`
	// ReviewPending: đã thấy khoản chuyển theo mã này nhưng không tự ghi nhận được (hoá đơn đã huỷ / hết hạn, sai số
	// tiền): đang chờ quản trị viên đối soát. Chỉ có ở kết quả kiểm tra thanh toán.
	ReviewPending bool `json:"review_pending,omitempty"`
}

// PlatformFeePaymentReviewResponse — khoản chuyển cần admin đối soát.
type PlatformFeePaymentReviewResponse struct {
	ID                uuid.UUID       `json:"id"`
	InvoiceID         uuid.UUID       `json:"invoice_id"`
	PaymentCode       string          `json:"payment_code"`
	InvoiceStatus     string          `json:"invoice_status"`
	InvoiceAmount     decimal.Decimal `json:"invoice_amount"`
	OwnerType         string          `json:"owner_type"`
	OwnerID           uuid.UUID       `json:"owner_id"`
	OwnerName         string          `json:"owner_name"`
	BankTransactionID string          `json:"bank_transaction_id"`
	Amount            decimal.Decimal `json:"amount"`
	TransactionAt     *time.Time      `json:"transaction_at,omitempty"`
	Reason            string          `json:"reason"`
	Status            string          `json:"status"`
	Resolution        *string         `json:"resolution,omitempty"`
	Note              *string         `json:"note,omitempty"`
	ResolvedBy        *uuid.UUID      `json:"resolved_by,omitempty"`
	ResolvedAt        *time.Time      `json:"resolved_at,omitempty"`
	CreatedAt         time.Time       `json:"created_at"`
}

type PlatformFeePaymentReviewListResponse struct {
	Items    []PlatformFeePaymentReviewResponse `json:"items"`
	Total    int64                              `json:"total"`
	Page     int                                `json:"page"`
	PageSize int                                `json:"page_size"`
}

// PlatformFeeResolveReviewRequest — admin xử lý khoản chuyển cần đối soát: EXTEND = ghi nhận hoá đơn (cộng hạn theo kỳ
// của hoá đơn), REFUND = đã hoàn tiền ngoài hệ thống (chỉ đóng mục). Cả hai đều tiêu thụ giao dịch ngân hàng.
type PlatformFeeResolveReviewRequest struct {
	Action string  `json:"action" validate:"required,oneof=EXTEND REFUND"`
	Note   *string `json:"note" validate:"omitempty,max=1000"`
}

type PlatformFeeInvoiceListResponse struct {
	Items    []PlatformFeeInvoiceResponse `json:"items"`
	Total    int64                        `json:"total"`
	Page     int                          `json:"page"`
	PageSize int                          `json:"page_size"`
}
