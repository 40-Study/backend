package service

// Vòng đời hoá đơn phí sàn trên Postgres thật: trả một kỳ huỷ các hoá đơn chờ khác, hoá đơn đã huỷ / hết hạn không
// bao giờ tự cộng hạn (vào hàng đối soát), hoá đơn chờ hết hạn sau 30 ngày, sửa giá mức huỷ hoá đơn chờ, job đối chiếu
// xoay vòng, Unassign không deadlock với ghi nhận thanh toán, luật báo trước 30 ngày khi gán mức.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// trả kỳ năm thì hoá đơn tháng còn chờ bị huỷ; tiền tới sau đó cho hoá đơn tháng không cộng hạn mà vào hàng
// đối soát. Admin hoàn tiền thì đóng mục mà không cộng hạn.
func TestPlatformFee_PayingOnePeriodCancelsOthersAndLateMoneyGoesToReview(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-life-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	monthly, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn tháng: %v", err)
	}
	yearly, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodYearly)
	if err != nil {
		t.Fatalf("hoá đơn năm: %v", err)
	}
	f.bank.pay(yearly.PaymentCode, "PF-Y-"+uuid.NewString()[:8], "4800000", f.now)
	if got, err := f.svc.VerifyMyInvoice(ctx, owner, yearly.ID); err != nil || got.Status != model.PlatformInvoicePaid {
		t.Fatalf("trả kỳ năm: %+v err=%v", got, err)
	}
	m := f.invoice(monthly.ID)
	if m.Status != model.PlatformInvoiceCancelled || m.CancelReason == nil || *m.CancelReason != model.PlatformInvoiceCancelSuperseded {
		t.Fatalf("hoá đơn tháng còn chờ phải bị huỷ (SUPERSEDED): %+v", m)
	}
	after := f.sub(sub.ID).PaidUntil

	late := "PF-M-" + uuid.NewString()[:8]
	f.bank.pay(monthly.PaymentCode, late, "500000", f.now)
	got, err := f.svc.VerifyMyInvoice(ctx, owner, monthly.ID)
	if err != nil || got.Status != model.PlatformInvoiceCancelled || !got.ReviewPending {
		t.Fatalf("tiền cho hoá đơn đã huỷ: phải vào đối soát, không ghi nhận: %+v err=%v", got, err)
	}
	if s := f.sub(sub.ID); !s.PaidUntil.Equal(after) {
		t.Fatalf("hoá đơn đã huỷ không được cộng hạn: %s muốn %s", s.PaidUntil, after)
	}
	rv := f.review(late)
	if rv.Status != model.PlatformPaymentReviewOpen || rv.Reason != model.PlatformPaymentReviewInvoiceCancelled || !rv.Amount.Equal(pfDec("500000")) {
		t.Fatalf("mục đối soát sai: %+v", rv)
	}
	// Job quét lại không cộng hạn, không tạo mục trùng.
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	var n int64
	f.db.Model(&model.PlatformFeePaymentReview{}).Where("invoice_id = ?", monthly.ID).Count(&n)
	if s := f.sub(sub.ID); n != 1 || !s.PaidUntil.Equal(after) {
		t.Fatalf("quét lại: %d mục, hạn %s", n, s.PaidUntil)
	}
	// Danh sách hoá đơn của đối tác cho thấy tiền đã tới và đang chờ đối soát (không chỉ "Đã huỷ").
	if !myInvoiceReviewPending(t, f, owner, monthly.ID) || myInvoiceReviewPending(t, f, owner, yearly.ID) {
		t.Fatal("review_pending trong danh sách: muốn true cho hoá đơn tháng (có khoản chờ), false cho hoá đơn năm")
	}
	if _, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: model.PlatformPaymentReviewRefund}); err != nil {
		t.Fatalf("admin hoàn tiền: %v", err)
	}
	if myInvoiceReviewPending(t, f, owner, monthly.ID) {
		t.Fatal("đã xử lý đối soát: review_pending phải tắt")
	}
	if s := f.sub(sub.ID); !s.PaidUntil.Equal(after) {
		t.Fatalf("hoàn tiền không cộng hạn: %s", s.PaidUntil)
	}
	var used int64
	f.db.Model(&model.BankTransactionUsage{}).Where("bank_transaction_id = ?", late).Count(&used)
	if used != 1 {
		t.Fatalf("giao dịch đã hoàn phải bị tiêu thụ (không trả được khoản khác), có %d", used)
	}
}

// hoá đơn chờ hết hạn sau 30 ngày — không dùng lại, tiền tới sau hạn không tự ghi nhận; job huỷ hoá đơn quá hạn;
// sửa giá mức huỷ hoá đơn chờ (không trả được theo giá cũ).
func TestPlatformFee_PendingInvoicesExpireAndRepriceCancels(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-expire-inv")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	far := f.now.Add(200 * 24 * time.Hour)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, &far)
	old, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	if d := old.ExpiresAt.Sub(f.now); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("hạn trả của hoá đơn phải ~30 ngày: %s", d)
	}

	f.advance(31 * 24 * time.Hour)
	fresh, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil || fresh.ID == old.ID {
		t.Fatalf("hoá đơn quá hạn trả không được dùng lại: %v err=%v", fresh, err)
	}
	if inv := f.invoice(old.ID); inv.Status != model.PlatformInvoiceCancelled || *inv.CancelReason != model.PlatformInvoiceCancelExpired {
		t.Fatalf("hoá đơn quá hạn phải bị huỷ (EXPIRED): %+v", inv)
	}
	txn := "PF-OLD-" + uuid.NewString()[:8]
	f.bank.pay(old.PaymentCode, txn, "500000", f.now)
	if got, err := f.svc.VerifyMyInvoice(ctx, owner, old.ID); err != nil || got.Status == model.PlatformInvoicePaid || !got.ReviewPending {
		t.Fatalf("tiền cho hoá đơn quá hạn không được tự ghi nhận: %+v err=%v", got, err)
	}
	if s := f.sub(sub.ID); !s.PaidUntil.Equal(far) {
		t.Fatalf("không được cộng hạn: %s", s.PaidUntil)
	}

	// Hoá đơn chờ quá hạn (cả dòng job chưa đụng tới) bị job huỷ theo lô.
	stale, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodQuarterly)
	if err != nil {
		t.Fatalf("hoá đơn quý: %v", err)
	}
	f.advance(32 * 24 * time.Hour)
	if res := f.svc.ReconcilePendingInvoices(ctx, f.now); res.Expired < 1 {
		t.Fatalf("job phải huỷ hoá đơn quá hạn: %+v", res)
	}
	if inv := f.invoice(stale.ID); inv.Status != model.PlatformInvoiceCancelled {
		t.Fatalf("hoá đơn quý quá hạn: %s", inv.Status)
	}

	// Sửa giá mức: hoá đơn chờ của mức bị huỷ.
	pending, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn mới: %v", err)
	}
	if _, err := f.svc.UpdateTier(ctx, tier.ID, dto.PlatformFeeTierRequest{Target: tier.Target, Name: tier.Name, Scale: tier.Scale,
		MonthlyPrice: pfDec("600000"), QuarterlyPrice: pfDec("1600000"), YearlyPrice: pfDec("5600000")}); err != nil {
		t.Fatalf("sửa giá: %v", err)
	}
	if inv := f.invoice(pending.ID); inv.Status != model.PlatformInvoiceCancelled || *inv.CancelReason != model.PlatformInvoiceCancelTierChanged {
		t.Fatalf("sửa giá phải huỷ hoá đơn chờ theo giá cũ: %+v", inv)
	}
	repriced, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil || !repriced.Amount.Equal(pfDec("600000")) {
		t.Fatalf("hoá đơn mới theo giá mới: %+v err=%v", repriced, err)
	}
}

// job đối chiếu xoay vòng — hoá đơn vừa kiểm xuống cuối hàng, nên quá trần mỗi lượt cũng không hoá đơn nào bị bỏ
// đói; mọi hoá đơn chờ còn hạn đều được xét (không giới hạn 40 ngày như trước).
func TestPlatformFee_SweepRotatesAcrossAllPendingInvoices(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	tier := f.tier(model.PlatformFeeTargetTeacher)
	var ids []uuid.UUID
	for i := 0; i < 3; i++ {
		u := f.user("pf-sweep")
		f.assign(model.PlatformFeeTargetTeacher, u.ID, tier.ID, nil)
		inv, err := f.svc.CreateInvoice(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: u.ID}, u.ID, model.PlatformFeePeriodMonthly)
		if err != nil {
			t.Fatalf("hoá đơn: %v", err)
		}
		ids = append(ids, inv.ID)
	}
	mine := map[uuid.UUID]bool{ids[0]: true, ids[1]: true, ids[2]: true}
	seen := map[uuid.UUID]bool{}
	for round := 0; round < 40 && len(seen) < 3; round++ {
		batch, err := f.repo.ListSweepInvoices(ctx, f.now, f.now.Add(-7*24*time.Hour), 1)
		if err != nil || len(batch) != 1 {
			t.Fatalf("lượt %d: %v %v", round, batch, err)
		}
		if mine[batch[0].ID] {
			seen[batch[0].ID] = true
		}
		if err := f.repo.MarkInvoiceChecked(ctx, batch[0].ID, f.now.Add(time.Duration(round+1)*time.Second)); err != nil {
			t.Fatalf("ghi lần kiểm: %v", err)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("xoay vòng phải tới mọi hoá đơn chờ, mới thấy %d/3", len(seen))
	}
}

// Unassign khoá đăng ký TRƯỚC hoá đơn (cùng thứ tự với ghi nhận thanh toán). Giao dịch đang giữ khoá đăng ký rồi
// cập nhật hoá đơn (như payInvoiceTx) không bị Unassign chạy song song làm deadlock.
func TestPlatformFee_UnassignLockOrderMatchesPayment(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-deadlock")
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	inv, err := f.svc.CreateInvoice(ctx, PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	tx := f.db.Begin()
	if _, err := repository.LockSubscriptionTx(tx, sub.ID); err != nil {
		tx.Rollback()
		t.Fatalf("khoá đăng ký: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- f.svc.Unassign(ctx, sub.ID) }()
	time.Sleep(500 * time.Millisecond) // để Unassign chạy tới chỗ chờ khoá
	upd := tx.Exec("SET LOCAL lock_timeout = '3s'")
	if upd.Error == nil {
		upd = tx.Model(&model.PlatformFeeInvoice{}).Where("id = ?", inv.ID).Update("last_checked_at", f.now)
	}
	if upd.Error != nil {
		tx.Rollback()
		<-done
		t.Fatalf("Unassign đã giữ khoá hoá đơn trước khoá đăng ký (thứ tự khoá ngược với thanh toán): %v", upd.Error)
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatalf("commit: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Unassign: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Unassign treo")
	}
	if got := f.invoice(inv.ID); got.Status != model.PlatformInvoiceCancelled {
		t.Fatalf("Unassign phải huỷ hoá đơn chờ: %s", got.Status)
	}
}

// hạn đóng phí dưới 30 ngày (gán lần đầu hoặc rút ngắn) bị từ chối trừ khi admin chọn force_short_notice; gia hạn
// thêm thì được. Gán mặc định chỉ gửi MỘT thông báo (không thêm mốc 30 ngày trùng ở lượt job kế tiếp).
func TestPlatformFee_AssignEnforcesThirtyDayNotice(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	tier := f.tier(model.PlatformFeeTargetTeacher)
	teacher := f.user("pf-notice-rule")
	short := f.now.Add(3 * 24 * time.Hour)
	req := dto.PlatformFeeAssignRequest{OwnerType: model.PlatformFeeTargetTeacher, OwnerID: teacher.ID, TierID: tier.ID, PaidUntil: &short}
	if _, err := f.svc.Assign(ctx, f.admin.ID, req); !errors.Is(err, ErrPlatformFeeShortNotice) {
		t.Fatalf("gán lần đầu hạn 3 ngày phải bị từ chối: err=%v", err)
	}
	ok := f.now.Add(45 * 24 * time.Hour)
	req.PaidUntil = &ok
	sub, err := f.svc.Assign(ctx, f.admin.ID, req)
	if err != nil {
		t.Fatalf("hạn 45 ngày: %v", err)
	}
	req.PaidUntil = &short
	if _, err := f.svc.Assign(ctx, f.admin.ID, req); !errors.Is(err, ErrPlatformFeeShortNotice) {
		t.Fatalf("rút hạn xuống 3 ngày phải bị từ chối: err=%v", err)
	}
	req.ForceShortNotice = true
	if _, err := f.svc.Assign(ctx, f.admin.ID, req); err != nil {
		t.Fatalf("admin chủ động cho hạn ngắn: %v", err)
	}
	if s := f.sub(sub.ID); !s.PaidUntil.Equal(short) {
		t.Fatalf("hạn sau force: %s", s.PaidUntil)
	}

	other := f.user("pf-notice-default")
	before := len(f.notes.titles())
	f.assign(model.PlatformFeeTargetTeacher, other.ID, tier.ID, nil)
	f.svc.RunPeriodJob(ctx, f.now)
	f.notes.mu.Lock()
	var toOther int
	for _, n := range f.notes.sent[before:] {
		for _, id := range n.UserIDs {
			if id == other.ID {
				toOther++
			}
		}
	}
	f.notes.mu.Unlock()
	if toOther != 1 {
		t.Fatalf("gán mặc định (30 ngày) chỉ gửi 1 thông báo, có %d", toOther)
	}
}

// Job kỳ duyệt đăng ký theo trang keyset: trang sau tiếp đúng sau trang trước, không lặp, không sót.
func TestPlatformFee_DueSubscriptionsPageByKeyset(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	tier := f.tier(model.PlatformFeeTargetTeacher)
	want := map[uuid.UUID]bool{}
	for i := 0; i < 3; i++ {
		u := f.user("pf-page")
		pu := f.now.Add(time.Duration(5+i) * 24 * time.Hour)
		want[f.assign(model.PlatformFeeTargetTeacher, u.ID, tier.ID, &pu).ID] = true
	}
	seen := map[uuid.UUID]bool{}
	var after *repository.SubscriptionCursor
	for page := 0; page < 50; page++ {
		subs, err := f.repo.ListExpiringSubscriptions(ctx, f.now, f.now.AddDate(0, 0, 30), after, 1)
		if err != nil {
			t.Fatalf("trang %d: %v", page, err)
		}
		if len(subs) == 0 {
			break
		}
		if seen[subs[0].ID] {
			t.Fatalf("trang lặp đăng ký %s", subs[0].ID)
		}
		seen[subs[0].ID] = true
		after = &repository.SubscriptionCursor{PaidUntil: subs[0].PaidUntil, ID: subs[0].ID}
	}
	for id := range want {
		if !seen[id] {
			t.Fatalf("duyệt trang bỏ sót đăng ký %s", id)
		}
	}
}

func myInvoiceReviewPending(t *testing.T, f *pfFixture, owner PlatformFeeOwner, invoiceID uuid.UUID) bool {
	t.Helper()
	list, err := f.svc.MyInvoices(context.Background(), owner, "", 1, 50)
	if err != nil {
		t.Fatalf("MyInvoices: %v", err)
	}
	for _, it := range list.Items {
		if it.ID == invoiceID {
			return it.ReviewPending
		}
	}
	t.Fatalf("không thấy hoá đơn %s trong danh sách", invoiceID)
	return false
}

// Đối tác chuyển hai lần cho cùng một hoá đơn: lần sau không cộng hạn nữa, được job quét (hoá đơn trả trong 7 ngày)
// ghi vào hàng đối soát với lý do DUPLICATE, chỉ một lần; admin không gia hạn được bằng khoản đó, chỉ hoàn tiền.
func TestPlatformFee_SecondTransferOnPaidInvoiceGoesToReview(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-dup-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	inv, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	f.bank.pay(inv.PaymentCode, "PF-D1-"+uuid.NewString()[:8], "500000", f.now)
	if got, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID); err != nil || got.Status != model.PlatformInvoicePaid {
		t.Fatalf("lần trả đầu: %+v err=%v", got, err)
	}
	paidUntil := f.sub(sub.ID).PaidUntil

	second := "PF-D2-" + uuid.NewString()[:8]
	f.bank.pay(inv.PaymentCode, second, "500000", f.now)
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	rv := f.review(second)
	if rv.Reason != model.PlatformPaymentReviewDuplicate || rv.Status != model.PlatformPaymentReviewOpen || rv.InvoiceID != inv.ID {
		t.Fatalf("khoản chuyển thứ hai phải vào đối soát (DUPLICATE): %+v", rv)
	}
	var n int64
	f.db.Model(&model.PlatformFeePaymentReview{}).Where("invoice_id = ?", inv.ID).Count(&n)
	if n != 1 {
		t.Fatalf("quét hai lần: %d mục đối soát, muốn 1 (khoản đã dùng để trả không vào đối soát)", n)
	}
	if s := f.sub(sub.ID); !s.PaidUntil.Equal(paidUntil) {
		t.Fatalf("khoản chuyển thêm không được tự cộng hạn: %s muốn %s", s.PaidUntil, paidUntil)
	}
	if _, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: model.PlatformPaymentReviewExtend}); !errors.Is(err, ErrPlatformFeeReviewPaid) {
		t.Fatalf("gia hạn bằng khoản trùng của hoá đơn đã trả: err=%v, muốn ErrPlatformFeeReviewPaid", err)
	}
	if _, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: model.PlatformPaymentReviewRefund}); err != nil {
		t.Fatalf("hoàn tiền khoản trùng: %v", err)
	}

	// Hoá đơn trả quá 7 ngày không còn được quét.
	late := "PF-D3-" + uuid.NewString()[:8]
	f.bank.pay(inv.PaymentCode, late, "500000", f.now)
	f.svc.ReconcilePendingInvoices(ctx, f.now.Add(8*24*time.Hour))
	if f.db.Where("bank_transaction_id = ?", late).First(&model.PlatformFeePaymentReview{}).Error == nil {
		t.Fatal("hoá đơn trả quá 7 ngày không được quét lại")
	}
}

// Khoản đối soát mà giao dịch đã có dòng sử dụng (đã được ghi nhận ở đường khác): REFUND và EXTEND đều trả 409
// PLATFORM_FEE_TXN_USED, mục vẫn mở, không đóng "đã hoàn tiền" cho tiền thực ra đã được cộng hạn.
func TestPlatformFee_ResolveReviewWithUsedTransactionConflicts(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-used-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	monthly, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn tháng: %v", err)
	}
	yearly, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodYearly)
	if err != nil {
		t.Fatalf("hoá đơn năm: %v", err)
	}
	f.bank.pay(yearly.PaymentCode, "PF-UY-"+uuid.NewString()[:8], "4800000", f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, yearly.ID); err != nil {
		t.Fatalf("trả kỳ năm: %v", err)
	}
	txn := "PF-UM-" + uuid.NewString()[:8]
	f.bank.pay(monthly.PaymentCode, txn, "500000", f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, monthly.ID); err != nil {
		t.Fatalf("tiền cho hoá đơn đã huỷ: %v", err)
	}
	rv := f.review(txn)
	// Giao dịch bị ghi nhận ở đường khác trong lúc mục còn mở.
	if err := f.db.Create(&model.BankTransactionUsage{BankTransactionID: txn, ReferenceType: model.BankTransactionReferencePlatformInvoice,
		ReferenceID: uuid.New()}).Error; err != nil {
		t.Fatalf("ghi dòng sử dụng: %v", err)
	}
	for _, action := range []string{model.PlatformPaymentReviewRefund, model.PlatformPaymentReviewExtend} {
		if _, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: action}); !errors.Is(err, ErrPlatformFeeReviewTxnUsed) {
			t.Errorf("%s với giao dịch đã dùng: err=%v, muốn ErrPlatformFeeReviewTxnUsed (409)", action, err)
		}
	}
	if got := f.review(txn); got.Status != model.PlatformPaymentReviewOpen {
		t.Fatalf("mục phải vẫn mở: %+v", got)
	}
}

// Đổi giá mức đang chạy song song với tạo hoá đơn: hoá đơn tạo trong lúc đó chờ việc đổi giá xong rồi lấy giá mới,
// không có hoá đơn chờ nào giữ giá cũ.
func TestPlatformFee_InvoiceCreatedDuringRepriceUsesNewPrice(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-reprice-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)

	// Việc đổi giá đang giữ khoá dòng mức phí (chưa commit).
	reprice := f.db.Begin()
	if err := reprice.Model(&model.PlatformFeeTier{}).Where("id = ?", tier.ID).Update("monthly_price", pfDec("600000")).Error; err != nil {
		t.Fatalf("đổi giá: %v", err)
	}
	type result struct {
		inv *dto.PlatformFeeInvoiceResponse
		err error
	}
	done := make(chan result, 1)
	go func() {
		inv, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
		done <- result{inv, err}
	}()
	select {
	case r := <-done:
		reprice.Rollback()
		t.Fatalf("tạo hoá đơn không chờ việc đổi giá đang dở: %+v err=%v", r.inv, r.err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := reprice.Commit().Error; err != nil {
		t.Fatalf("commit đổi giá: %v", err)
	}
	r := <-done
	if r.err != nil || !r.inv.Amount.Equal(pfDec("600000")) {
		t.Fatalf("hoá đơn tạo trong lúc đổi giá: %+v err=%v, muốn giá mới 600000", r.inv, r.err)
	}
}

// Admin gia hạn từ hàng đối soát cùng lúc job quét và một lần bấm gia hạn nữa: chỉ cộng hạn đúng một kỳ, giao dịch
// được dùng đúng một lần, lần bấm thua nhận "đã xử lý".
func TestPlatformFee_ExtendReviewRacingSweepExtendsOnce(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-race-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	sub := f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	monthly, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn tháng: %v", err)
	}
	yearly, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodYearly)
	if err != nil {
		t.Fatalf("hoá đơn năm: %v", err)
	}
	f.bank.pay(yearly.PaymentCode, "PF-RY-"+uuid.NewString()[:8], "4800000", f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, yearly.ID); err != nil {
		t.Fatalf("trả kỳ năm: %v", err)
	}
	txn := "PF-RM-" + uuid.NewString()[:8]
	f.bank.pay(monthly.PaymentCode, txn, "500000", f.now)
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	rv := f.review(txn)
	beforeSub := f.sub(sub.ID)
	before := beforeSub.PaidUntil

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := f.svc.ResolvePaymentReview(ctx, f.admin.ID, rv.ID, dto.PlatformFeeResolveReviewRequest{Action: model.PlatformPaymentReviewExtend})
			errs <- err
		}()
		go func() {
			defer wg.Done()
			<-start
			f.svc.ReconcilePendingInvoices(ctx, f.now)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	won, resolved := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			won++
		case errors.Is(err, ErrPlatformFeeReviewResolved):
			resolved++
		default:
			t.Fatalf("lỗi lạ khi gia hạn đồng thời: %v", err)
		}
	}
	if won != 1 || resolved != 1 {
		t.Fatalf("gia hạn đồng thời: %d thắng, %d nhận đã xử lý; muốn 1 và 1", won, resolved)
	}
	var used int64
	f.db.Model(&model.BankTransactionUsage{}).Where("bank_transaction_id = ?", txn).Count(&used)
	if used != 1 {
		t.Fatalf("giao dịch dùng %d lần, muốn 1", used)
	}
	anchor := 0
	if beforeSub.AnchorDay != nil {
		anchor = *beforeSub.AnchorDay
	}
	_, want, _ := extendPaidUntil(before, f.now, f.now, 1, anchor)
	if after := f.sub(sub.ID).PaidUntil; !after.Equal(want) {
		t.Fatalf("hạn %s -> %s, muốn %s (cộng đúng một kỳ tháng)", before, after, want)
	}
	if inv := f.invoice(monthly.ID); inv.Status != model.PlatformInvoicePaid {
		t.Fatalf("hoá đơn tháng sau khi gia hạn: %+v", inv)
	}
}

// Đồng hồ ghim (UTC, có nano giây như Linux) quanh nửa đêm giờ Việt Nam và giờ CI đã từng lỗi: gán hạn, nhắc hạn và job
// kỳ dùng giá trị đọc lại từ DB, nên hạn lưu đúng tới micro giây, số ngày còn lại đúng, và thông báo nhắc không lặp.
func TestPlatformFee_PinnedUTCClockAroundVietnamMidnight(t *testing.T) {
	for _, at := range []time.Time{
		time.Date(2026, 12, 2, 16, 59, 59, 999999999, time.UTC), // 23:59:59.999 giờ VN
		time.Date(2026, 12, 2, 17, 0, 0, 1, time.UTC),           // 00:00:00 giờ VN hôm sau
		time.Date(2026, 12, 2, 23, 4, 55, 898711123, time.UTC),  // 06:04 giờ VN, lúc CI chạy
	} {
		t.Run(at.Format(time.RFC3339Nano), func(t *testing.T) {
			f := newPFFixture(t)
			f.now = at
			ctx := context.Background()
			teacher := f.user("pf-pinned")
			owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
			tier := f.tier(model.PlatformFeeTargetTeacher)
			due := at.Add(20 * 24 * time.Hour)
			req := dto.PlatformFeeAssignRequest{OwnerType: model.PlatformFeeTargetTeacher, OwnerID: teacher.ID, TierID: tier.ID,
				PaidUntil: &due, ForceShortNotice: true}
			sub, err := f.svc.Assign(ctx, f.admin.ID, req)
			if err != nil {
				t.Fatalf("gán: %v", err)
			}
			if got := f.sub(sub.ID).PaidUntil; got.Sub(due).Abs() >= time.Microsecond {
				t.Fatalf("hạn lưu %s, muốn %s (sai lệch phải < 1µs)", got, due)
			}
			my, err := f.svc.My(ctx, owner)
			if err != nil || my.Subscription == nil || my.Subscription.DaysLeft != 20 || my.Subscription.Locked {
				t.Fatalf("còn 20 ngày, chưa khoá: %+v err=%v", my, err)
			}
			notices := len(f.notes.titles())
			f.svc.RunPeriodJob(ctx, at)
			f.svc.RunPeriodJob(ctx, at.Add(time.Hour))
			if n := len(f.notes.titles()); n != notices {
				t.Fatalf("job kỳ lặp lại nhắc hạn đã báo lúc gán: %d -> %d thông báo", notices, n)
			}
		})
	}
}

// Danh sách hoá đơn của quản trị viên nêu tên đối tác (giảng viên), không chỉ loại đối tác.
func TestPlatformFee_AdminInvoiceListNamesTheOwner(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-admin-list-teacher")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	tier := f.tier(model.PlatformFeeTargetTeacher)
	f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	if _, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly); err != nil {
		t.Fatalf("hoá đơn tháng: %v", err)
	}

	list, err := f.svc.ListInvoicesAdmin(ctx, nil, "", 1, 20)
	if err != nil || len(list.Items) == 0 {
		t.Fatalf("danh sách hoá đơn admin: %+v err=%v", list, err)
	}
	// Giảng viên chưa có họ tên thì hiện tên đăng nhập, không bao giờ để trống.
	want := teacher.UserName
	found := false
	for _, it := range list.Items {
		if it.OwnerID != teacher.ID {
			continue
		}
		found = true
		if it.OwnerName != want {
			t.Fatalf("owner_name = %q, muốn %q", it.OwnerName, want)
		}
	}
	if !found {
		t.Fatal("danh sách admin không có hoá đơn của đối tác vừa tạo")
	}
}
