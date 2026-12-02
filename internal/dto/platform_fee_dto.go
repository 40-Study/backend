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
	// SubscriptionCount: số đối tác đang được gán mức này (chỉ có ở danh sách admin).
	SubscriptionCount int64     `json:"subscription_count"`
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
	TierID           uuid.UUID         `json:"tier_id"`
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
}

type PlatformFeeInvoiceListResponse struct {
	Items    []PlatformFeeInvoiceResponse `json:"items"`
	Total    int64                        `json:"total"`
	Page     int                          `json:"page"`
	PageSize int                          `json:"page_size"`
}
