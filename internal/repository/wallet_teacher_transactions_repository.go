package repository

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Teacher wallet history is a ledger of entries per order_item of the teacher's courses:
//   - "sale":   the item was sold (one per item);
//   - "refund": the paid item was refunded (only for orders in status "refunded").
//
// A refunded order therefore shows its sale AND its refund, which cancel out, exactly as
// GetTeacherEarnings ignores refunded orders. Fee and teacher share come from the same
// teacherItemFeeShareSQL split as GetTeacherEarnings, so the entries reconcile with total_earnings.
const (
	TeacherEntrySale   = "sale"
	TeacherEntryRefund = "refund"
)

// TeacherSettledOrderStatuses: order statuses that moved money, the default history scope.
var TeacherSettledOrderStatuses = []string{"completed", "refunded"}

// TeacherTransactionFilter selects history entries. OrderStatuses empty = TeacherSettledOrderStatuses;
// EntryType empty = both kinds.
type TeacherTransactionFilter struct {
	OrderStatuses []string
	EntryType     string
}

// TeacherTransactionRow is one ledger entry of the teacher wallet history.
type TeacherTransactionRow struct {
	EntryType     string
	OrderItemID   uuid.UUID
	OrderID       uuid.UUID
	OrderNumber   string
	OrderStatus   string
	PaymentMethod *string
	CourseName    string
	CourseID      uuid.UUID
	BuyerName     string
	FinalPrice    decimal.Decimal
	PlatformFee   decimal.Decimal
	Currency      string
	CreatedAt     time.Time
	PaidAt        *time.Time
	RefundedAt    *time.Time
	OccurredAt    time.Time
}

const teacherTransactionItemsSQL = `WITH items AS (
	SELECT order_items.id AS order_item_id, orders.id AS order_id, orders.order_number,
		orders.status AS order_status, orders.payment_method,
		courses.title AS course_name, courses.id AS course_id,
		COALESCE(NULLIF(BTRIM(users.full_name), ''), users.user_name) AS buyer_name,
		order_items.final_price, COALESCE(item_fee.fee_share, 0) AS platform_fee,
		orders.currency, orders.created_at, orders.paid_at, orders.refunded_at
	FROM order_items
	JOIN orders ON orders.id = order_items.order_id
	JOIN courses ON courses.id = order_items.course_id AND courses.organization_id IS NULL
	JOIN users ON users.id = orders.user_id
	LEFT JOIN ` + teacherItemFeeShareSQL + ` ON item_fee.id = order_items.id
	WHERE courses.instructor_id = ? AND orders.status IN ?
), entries AS (
	SELECT items.*, 'sale' AS entry_type, COALESCE(items.paid_at, items.created_at) AS occurred_at
	FROM items WHERE ? IN ('', 'sale')
	UNION ALL
	SELECT items.*, 'refund' AS entry_type, COALESCE(items.refunded_at, items.paid_at, items.created_at) AS occurred_at
	FROM items WHERE items.order_status = 'refunded' AND ? IN ('', 'refund')
)
`

// GetTeacherTransactions returns one page of ledger entries, newest first, and the total entry count.
func (r *WalletRepository) GetTeacherTransactions(teacherID uuid.UUID, f TeacherTransactionFilter, page, limit int) ([]TeacherTransactionRow, int64, error) {
	statuses := f.OrderStatuses
	if len(statuses) == 0 {
		statuses = TeacherSettledOrderStatuses
	}
	// Thứ tự tham số theo vị trí trong SQL: subquery phí (trong LEFT JOIN) đứng trước WHERE.
	args := []interface{}{[]uuid.UUID{teacherID}, teacherID, statuses, f.EntryType, f.EntryType}

	var total int64
	if err := r.db.Raw(teacherTransactionItemsSQL+`SELECT COUNT(*) FROM entries`, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}

	var rows []TeacherTransactionRow
	err := r.db.Raw(teacherTransactionItemsSQL+`SELECT * FROM entries
		ORDER BY occurred_at DESC, order_item_id DESC, entry_type DESC
		LIMIT ? OFFSET ?`, append(args, limit, (page-1)*limit)...).Scan(&rows).Error
	return rows, total, err
}
