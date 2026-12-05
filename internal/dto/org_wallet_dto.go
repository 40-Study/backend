package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// org_wallet_dto.go (ORG-3.1, ORG-3.2): ví doanh thu của tổ chức, chỉ đọc. Số dư luôn tính từ sổ cái.

// OrgWalletResponse — GET /organizations/:organization_id/wallet. Balance = TotalSales − TotalRefunded (cùng là phần tổ
// chức nhận sau phí nền tảng); chưa có bút toán nào thì mọi số bằng 0.
type OrgWalletResponse struct {
	OrganizationID uuid.UUID       `json:"organization_id"`
	Balance        decimal.Decimal `json:"balance"`
	TotalSales     decimal.Decimal `json:"total_sales"`
	TotalRefunded  decimal.Decimal `json:"total_refunded"`
	EntryCount     int64           `json:"entry_count"`
	Currency       string          `json:"currency"`
}

// OrgWalletTransaction — một bút toán. Amount mang dấu (sale dương, refund âm) và là phần tổ chức nhận;
// GrossAmount/PlatformFee là giá item và phí nền tảng của item đó (cùng dấu với Amount).
type OrgWalletTransaction struct {
	ID          uuid.UUID       `json:"id"`
	EntryType   string          `json:"entry_type"` // sale | refund
	OrderID     uuid.UUID       `json:"order_id"`
	OrderItemID uuid.UUID       `json:"order_item_id"`
	OrderNumber string          `json:"order_number"`
	CourseID    uuid.UUID       `json:"course_id"`
	CourseName  string          `json:"course_name"`
	GrossAmount decimal.Decimal `json:"gross_amount"`
	PlatformFee decimal.Decimal `json:"platform_fee"`
	Amount      decimal.Decimal `json:"amount"`
	Currency    string          `json:"currency"`
	OccurredAt  time.Time       `json:"occurred_at"`
}

// OrgWalletTransactionListResponse — GET /organizations/:organization_id/wallet/transactions?page=&limit=.
type OrgWalletTransactionListResponse struct {
	Transactions []OrgWalletTransaction `json:"transactions"`
	TotalCount   int64                  `json:"total_count"`
	Page         int                    `json:"page"`
	Limit        int                    `json:"limit"`
	TotalPages   int                    `json:"total_pages"`
}
