package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// WalletResponse represents the user's wallet summary
type WalletResponse struct {
	UserID        uuid.UUID       `json:"user_id"`
	TotalSpent    decimal.Decimal `json:"total_spent"`
	Currency      string          `json:"currency"`
	OrderCount    int64           `json:"order_count"`
}

// TransactionType classifies a transaction as income or expense
type TransactionType string

const (
	TransactionTypeIncome  TransactionType = "income"
	TransactionTypeExpense TransactionType = "expense"
)

// WalletTransaction is a single transaction item in history
type WalletTransaction struct {
	ID            uuid.UUID       `json:"id"`
	OrderNumber   string          `json:"order_number"`
	Amount        decimal.Decimal `json:"amount"`
	Currency      string          `json:"currency"`
	Type          TransactionType `json:"type"`
	Status        string          `json:"status"`
	PaymentMethod *string         `json:"payment_method,omitempty"`
	Description   string          `json:"description"`
	CreatedAt     time.Time       `json:"created_at"`
	PaidAt        *time.Time      `json:"paid_at,omitempty"`
}

// WalletTransactionListResponse is paginated transaction history
type WalletTransactionListResponse struct {
	Transactions []WalletTransaction `json:"transactions"`
	TotalCount   int64               `json:"total_count"`
	Page         int                 `json:"page"`
	Limit        int                 `json:"limit"`
	TotalPages   int                 `json:"total_pages"`
}

// ─── Teacher wallet DTOs ────────────────────────────────────────────────────

// TeacherWalletResponse is the teacher's earnings summary
type TeacherWalletResponse struct {
	UserID         uuid.UUID       `json:"user_id"`
	TotalEarnings  decimal.Decimal `json:"total_earnings"`
	TotalPaidOut   decimal.Decimal `json:"total_paid_out"`
	AvailBalance   decimal.Decimal `json:"available_balance"`
	Currency       string          `json:"currency"`
	OrderCount     int64           `json:"order_count"`
	BankName       *string         `json:"bank_name,omitempty"`
	BankAccountNum *string         `json:"bank_account_number,omitempty"`
	BankAccountNam *string         `json:"bank_account_name,omitempty"`

	// Phase 4: tổng yêu cầu rút đang xử lý (pending+approved), mức rút tối thiểu, và cờ "đang có
	// 1 yêu cầu chưa xong" (quyết định #7). AvailBalance có thể ÂM (quyết định #8).
	PendingWithdrawal   decimal.Decimal `json:"pending_withdrawal"`
	MinWithdrawalAmount decimal.Decimal `json:"min_withdrawal_amount"`
	HasOpenWithdrawal   bool            `json:"has_open_withdrawal"`
}

// Ledger direction of a teacher wallet entry.
const (
	TransactionDirectionIn   = "in"   // credits the wallet (sale of a paid order)
	TransactionDirectionOut  = "out"  // debits the wallet (refund of a paid order)
	TransactionDirectionNone = "none" // no money moved (unpaid order, only listed with ?status=)
)

// TeacherTransaction is one ledger entry of the teacher wallet history. ID is unique and stable per
// entry ("sale:<order_item_id>" / "refund:<order_item_id>"). Amount is the gross item price (legacy);
// NetAmount = Amount − PlatformFee is the teacher share, and BalanceEffect is NetAmount signed by
// Direction, so the sum of BalanceEffect over all default entries equals total_earnings.
// Type is legacy (refund entries stay "expense"); EntryType/Direction are the explicit fields.
type TeacherTransaction struct {
	ID            string          `json:"id"`
	EntryType     string          `json:"entry_type"`
	Direction     string          `json:"direction"`
	OrderItemID   uuid.UUID       `json:"order_item_id"`
	PlatformFee   decimal.Decimal `json:"platform_fee"`
	NetAmount     decimal.Decimal `json:"net_amount"`
	BalanceEffect decimal.Decimal `json:"balance_effect"`
	OccurredAt    time.Time       `json:"occurred_at"`
	RefundedAt    *time.Time      `json:"refunded_at,omitempty"`
	OrderID       uuid.UUID       `json:"order_id"`
	OrderNumber   string          `json:"order_number"`
	CourseName    string          `json:"course_name"`
	CourseID      uuid.UUID       `json:"course_id"`
	BuyerName     string          `json:"buyer_name"`
	Amount        decimal.Decimal `json:"amount"`
	Currency      string          `json:"currency"`
	Type          TransactionType `json:"type"`
	Status        string          `json:"status"`
	PaymentMethod *string         `json:"payment_method,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	PaidAt        *time.Time      `json:"paid_at,omitempty"`
}

// TeacherTransactionListResponse is paginated teacher transaction history
type TeacherTransactionListResponse struct {
	Transactions []TeacherTransaction `json:"transactions"`
	TotalCount   int64                `json:"total_count"`
	Page         int                  `json:"page"`
	Limit        int                  `json:"limit"`
	TotalPages   int                  `json:"total_pages"`
}

// UpdateBankInfoRequest is the request body for updating bank info
type UpdateBankInfoRequest struct {
	BankName          string `json:"bank_name" validate:"required"`
	BankAccountNumber string `json:"bank_account_number" validate:"required"`
	BankAccountName   string `json:"bank_account_name" validate:"required"`
}
