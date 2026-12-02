package service

// Vòng đời hoá đơn phí sàn trên Postgres thật: trả một kỳ huỷ các hoá đơn chờ khác, hoá đơn đã huỷ / hết hạn không
// bao giờ tự cộng hạn (vào hàng đối soát), hoá đơn chờ hết hạn sau 30 ngày, sửa giá mức huỷ hoá đơn chờ, job đối chiếu
// xoay vòng, Unassign không deadlock với ghi nhận thanh toán, luật báo trước 30 ngày khi gán mức.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// H3 + M2: trả kỳ năm thì hoá đơn tháng còn chờ bị huỷ; tiền tới sau đó cho hoá đơn tháng không cộng hạn mà vào hàng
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

// H3: hoá đơn chờ hết hạn sau 30 ngày — không dùng lại, tiền tới sau hạn không tự ghi nhận; job huỷ hoá đơn quá hạn;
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

// M3: job đối chiếu xoay vòng — hoá đơn vừa kiểm xuống cuối hàng, nên quá trần mỗi lượt cũng không hoá đơn nào bị bỏ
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

// M1: Unassign khoá đăng ký TRƯỚC hoá đơn (cùng thứ tự với ghi nhận thanh toán). Giao dịch đang giữ khoá đăng ký rồi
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

// M4: hạn đóng phí dưới 30 ngày (gán lần đầu hoặc rút ngắn) bị từ chối trừ khi admin chọn force_short_notice; gia hạn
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
