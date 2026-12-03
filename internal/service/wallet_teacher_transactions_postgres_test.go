package service

// Teacher wallet history (Postgres, isolated schema): only settled orders by default, an explicit
// refund entry, per-entry fee/net from the stored platform fee, unique ids, and the entries
// reconcile with total_earnings and available_balance of GET /wallet/teacher.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (f *withdrawalFixture) markPaid(orderID uuid.UUID, paidAt time.Time, refundedAt *time.Time) {
	f.t.Helper()
	if err := f.db.Model(&model.Order{}).Where("id = ?", orderID).
		Updates(map[string]interface{}{"paid_at": paidAt, "refunded_at": refundedAt}).Error; err != nil {
		f.t.Fatalf("mark paid: %v", err)
	}
}

func teacherTxAll(t *testing.T, f *withdrawalFixture, teacher uuid.UUID, filter repository.TeacherTransactionFilter) []dto.TeacherTransaction {
	t.Helper()
	res, err := f.wallet.GetTeacherTransactions(context.Background(), teacher, filter, 1, 100)
	if err != nil {
		t.Fatalf("GetTeacherTransactions(%+v): %v", filter, err)
	}
	if int(res.TotalCount) != len(res.Transactions) {
		t.Fatalf("total_count=%d but %d rows", res.TotalCount, len(res.Transactions))
	}
	return res.Transactions
}

func TestTeacherTransactions_LedgerReconcilesWithWallet(t *testing.T) {
	f := newWithdrawalFixture(t)
	ctx := context.Background()
	teacher, other := f.teacher(true), f.teacher(true)
	c1, c3, c4, c2 := f.course(teacher), f.course(teacher), f.course(teacher), f.course(other)
	base := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

	a := f.order("completed", 100000, orderLine{c1, 1000000})                      // net 900.000
	b := f.order("completed", 50000, orderLine{c3, 300000}, orderLine{c2, 700000}) // teacher: fee 15.000, net 285.000
	c := f.order("refunded", 40000, orderLine{c1, 400000})                         // +360.000 then -360.000
	g := f.order("completed", 10000, orderLine{c1, 333333}, orderLine{c4, 333333}, orderLine{c3, 333334})
	for i, id := range []uuid.UUID{a, b, g} {
		f.markPaid(id, base.Add(time.Duration(i)*time.Hour), nil)
	}
	refundedAt := base.Add(48 * time.Hour)
	f.markPaid(c, base.Add(30*time.Minute), &refundedAt)
	for _, st := range []string{"pending", "cancelled", "failed", "expired", "processing"} {
		f.order(st, 0, orderLine{c1, 500000})
	}
	f.payout(teacher, model.PayoutStatusCompleted, 200000)
	f.payout(teacher, model.PayoutStatusApproved, 100000)

	rows := teacherTxAll(t, f, teacher, repository.TeacherTransactionFilter{})
	// a(1) + b(teacher's 1 item) + c(sale+refund) + g(3 items of one order) = 7 entries.
	if len(rows) != 7 {
		t.Fatalf("default entries = %d, want 7: %+v", len(rows), rows)
	}
	ids := map[string]bool{}
	sum, fees := decimal.Zero, map[uuid.UUID]decimal.Decimal{}
	refunds := 0
	for _, r := range rows {
		if r.ID == "" || ids[r.ID] {
			t.Fatalf("id %q empty or duplicated", r.ID)
		}
		ids[r.ID] = true
		if r.Status != "completed" && r.Status != "refunded" {
			t.Fatalf("unsettled order %s (%s) in default history", r.OrderNumber, r.Status)
		}
		if !r.NetAmount.Equal(r.Amount.Sub(r.PlatformFee)) {
			t.Fatalf("net %s != amount %s - fee %s", r.NetAmount, r.Amount, r.PlatformFee)
		}
		switch r.EntryType {
		case repository.TeacherEntryRefund:
			refunds++
			if r.Direction != dto.TransactionDirectionOut || r.Type != dto.TransactionTypeExpense || r.OrderID != c ||
				!r.BalanceEffect.Equal(decimal.NewFromInt(-360000)) || !r.OccurredAt.Equal(refundedAt) {
				t.Fatalf("bad refund entry: %+v", r)
			}
		case repository.TeacherEntrySale:
			if r.Direction != dto.TransactionDirectionIn || r.Type != dto.TransactionTypeIncome || !r.BalanceEffect.Equal(r.NetAmount) {
				t.Fatalf("bad sale entry: %+v", r)
			}
			fees[r.OrderID] = fees[r.OrderID].Add(r.PlatformFee)
		default:
			t.Fatalf("entry_type %q", r.EntryType)
		}
		sum = sum.Add(r.BalanceEffect)
	}
	if refunds != 1 {
		t.Fatalf("refund entries = %d, want 1", refunds)
	}
	mustEqualDec(t, "fee of order a", fees[a], 100000)
	mustEqualDec(t, "teacher fee share of shared order b", fees[b], 15000)
	mustEqualDec(t, "fee of 3-item order g (rounding remainder kept)", fees[g], 10000)

	w, err := f.wallet.GetTeacherWallet(ctx, teacher)
	if err != nil {
		t.Fatal(err)
	}
	if !sum.Equal(w.TotalEarnings) {
		t.Fatalf("sum(balance_effect)=%s, total_earnings=%s", sum, w.TotalEarnings)
	}
	mustEqualDec(t, "total_earnings", w.TotalEarnings, 900000+285000+990000)
	if !sum.Sub(w.TotalPaidOut).Sub(w.PendingWithdrawal).Equal(w.AvailBalance) {
		t.Fatalf("sum %s - paid %s - pending %s != available %s", sum, w.TotalPaidOut, w.PendingWithdrawal, w.AvailBalance)
	}

	// Newest first: the refund (2 days later) leads.
	if rows[0].EntryType != repository.TeacherEntryRefund {
		t.Fatalf("first entry %+v, want the refund", rows[0])
	}

	// Pages concatenate to the same entries, no duplicates.
	seen := map[string]bool{}
	for page := 1; page <= 3; page++ {
		res, err := f.wallet.GetTeacherTransactions(ctx, teacher, repository.TeacherTransactionFilter{}, page, 3)
		if err != nil || res.TotalCount != 7 || res.TotalPages != 3 {
			t.Fatalf("page %d: %+v %v", page, res, err)
		}
		for _, r := range res.Transactions {
			if seen[r.ID] {
				t.Fatalf("id %s on two pages", r.ID)
			}
			seen[r.ID] = true
		}
	}
	if len(seen) != 7 {
		t.Fatalf("paged entries = %d, want 7", len(seen))
	}

	if got := teacherTxAll(t, f, teacher, repository.TeacherTransactionFilter{EntryType: repository.TeacherEntrySale}); len(got) != 6 {
		t.Fatalf("type=income -> %d entries, want 6", len(got))
	}
	if got := teacherTxAll(t, f, teacher, repository.TeacherTransactionFilter{EntryType: repository.TeacherEntryRefund}); len(got) != 1 || got[0].OrderID != c {
		t.Fatalf("type=refund -> %+v", got)
	}
	if got := teacherTxAll(t, f, teacher, repository.TeacherTransactionFilter{OrderStatuses: []string{"completed"}}); len(got) != 5 {
		t.Fatalf("status=completed -> %d entries, want 5", len(got))
	}
	pending := teacherTxAll(t, f, teacher, repository.TeacherTransactionFilter{OrderStatuses: []string{"pending"}})
	if len(pending) != 1 || pending[0].Direction != dto.TransactionDirectionNone || !pending[0].BalanceEffect.IsZero() ||
		!pending[0].PlatformFee.IsZero() || !pending[0].NetAmount.IsZero() {
		t.Fatalf("status=pending -> %+v", pending)
	}
	if got := teacherTxAll(t, f, other, repository.TeacherTransactionFilter{}); len(got) != 1 || !got[0].NetAmount.Equal(decimal.NewFromInt(665000)) {
		t.Fatalf("other teacher sees only own item: %+v", got)
	}

	// The fee split is scoped to the requested teachers' orders but still partitions the whole order,
	// so the shared order b gives each teacher the same share whether asked alone or together.
	byIDs, err := repository.NewWalletRepository(f.db).GetTeacherEarningsByIDs([]uuid.UUID{teacher, other})
	if err != nil {
		t.Fatal(err)
	}
	if !byIDs[teacher].Equal(w.TotalEarnings) || !byIDs[other].Equal(decimal.NewFromInt(665000)) {
		t.Fatalf("batched earnings %v, want teacher %s other 665000", byIDs, w.TotalEarnings)
	}
}
