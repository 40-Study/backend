package service

// Hoá đơn phí sàn đi chung đường thanh toán QR: trả xong báo qua PaymentCompletionNotifier (socket payment_status loại
// platform_fee_invoice + thông báo in-app payment_success, đúng một lần), và job đối chiếu chung
// (PaymentService.RunReconcileSweep) quét luôn hoá đơn phí sàn — không còn job 5 phút riêng.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestPlatformFee_PaidInvoiceNotifiesThroughSharedPaymentNotifierOnce(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-shared-notify")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	pusher, sender := &fakePaymentPusher{}, &fakeNotificationSender{}
	f.svc.SetCompletionNotifier(NewPaymentCompletionNotifier(pusher, sender))
	tier := f.tier(model.PlatformFeeTargetTeacher)
	f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	inv, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	f.bank.pay(inv.PaymentCode, "PF-SH-"+uuid.NewString()[:8], "500000", f.now)

	// Job chung ghi nhận (không ai bấm kiểm tra), rồi đối tác bấm kiểm tra: chỉ một lần báo.
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID); err != nil {
		t.Fatalf("kiểm tra lại: %v", err)
	}
	events := pusher.to(teacher.ID, inv.ID)
	if len(events) != 1 || events[0].ReferenceType != PaymentKindPlatformFeeInvoice || events[0].Status != "completed" ||
		events[0].Amount != "500000" || events[0].OrderID != "" {
		t.Fatalf("socket payment_status của hoá đơn phí sàn: %+v", events)
	}
	if len(sender.sent) != 1 || sender.sent[0].NotificationType != "payment_success" ||
		*sender.sent[0].ReferenceType != PaymentKindPlatformFeeInvoice || *sender.sent[0].ReferenceID != inv.ID {
		t.Fatalf("thông báo in-app: %+v", sender.sent)
	}
}

func TestPlatformFee_SharedReconcileSweepRunsPlatformFeeSweep(t *testing.T) {
	calls := 0
	payments := &PaymentService{}
	payments.SetPlatformFeeSweep(func(context.Context, time.Time) PlatformFeeSweepResult {
		calls++
		return PlatformFeeSweepResult{}
	})
	if err := payments.RunReconcileSweep(context.Background()); err != nil {
		t.Fatalf("RunReconcileSweep: %v", err)
	}
	if calls != 1 {
		t.Fatalf("job đối chiếu chung phải quét hoá đơn phí sàn đúng một lần mỗi lượt, gọi %d", calls)
	}
}
