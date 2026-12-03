package service

import (
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// teacherTransactionDTO maps one ledger row. Sale of a completed/refunded order credits the wallet,
// the refund entry debits the same net amount; a sale of an unpaid order moves nothing (net 0).
func teacherTransactionDTO(r repository.TeacherTransactionRow) dto.TeacherTransaction {
	net := r.FinalPrice.Sub(r.PlatformFee)
	direction, effect, legacyType := dto.TransactionDirectionNone, decimal.Zero, dto.TransactionTypeIncome
	switch {
	case r.EntryType == repository.TeacherEntryRefund:
		direction, effect, legacyType = dto.TransactionDirectionOut, net.Neg(), dto.TransactionTypeExpense
	case r.OrderStatus == "completed" || r.OrderStatus == "refunded":
		direction, effect = dto.TransactionDirectionIn, net
	}
	if direction == dto.TransactionDirectionNone {
		net = decimal.Zero // chưa có tiền vào ví: không có phần thực nhận
	}
	return dto.TeacherTransaction{
		ID:            r.EntryType + ":" + r.OrderItemID.String(),
		EntryType:     r.EntryType,
		Direction:     direction,
		OrderItemID:   r.OrderItemID,
		PlatformFee:   r.PlatformFee,
		NetAmount:     net,
		BalanceEffect: effect,
		OccurredAt:    r.OccurredAt,
		RefundedAt:    r.RefundedAt,
		OrderID:       r.OrderID,
		OrderNumber:   r.OrderNumber,
		CourseName:    r.CourseName,
		CourseID:      r.CourseID,
		BuyerName:     r.BuyerName,
		Amount:        r.FinalPrice,
		Currency:      r.Currency,
		Type:          legacyType,
		Status:        r.OrderStatus,
		PaymentMethod: r.PaymentMethod,
		CreatedAt:     r.CreatedAt,
		PaidAt:        r.PaidAt,
	}
}
