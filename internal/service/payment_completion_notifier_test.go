package service

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
)

type fakeNotificationSender struct {
	sent []dto.CreateNotificationDTO
	err  error
}

func (f *fakeNotificationSender) SendNotification(req dto.CreateNotificationDTO) error {
	f.sent = append(f.sent, req)
	return f.err
}

func TestPaymentCompletionNotifier_DedupesRecipientsAndSendsBothChannels(t *testing.T) {
	pusher, sender := &fakePaymentPusher{}, &fakeNotificationSender{}
	n := NewPaymentCompletionNotifier(pusher, sender)
	student, parent, ref := uuid.New(), uuid.New(), uuid.New()
	paidAt := time.Date(2026, 12, 2, 3, 4, 5, 0, time.UTC)

	n.Notify(PaymentCompleted{Kind: PaymentKindOrder, ReferenceID: ref, Amount: decimal.NewFromInt(499000), PaidAt: paidAt,
		Recipients: []uuid.UUID{student, uuid.Nil, parent, student}, Title: "t", Content: "c"})

	if len(pusher.pushes) != 2 {
		t.Fatalf("đẩy %d sự kiện, muốn 2 (học viên + phụ huynh, bỏ trùng và Nil)", len(pusher.pushes))
	}
	want := PaymentStatusEvent{ReferenceType: "order", ReferenceID: ref.String(), OrderID: ref.String(), Status: "completed",
		Amount: "499000", PaidAt: "2026-12-02T03:04:05Z"}
	if pusher.pushes[0].payload != want {
		t.Fatalf("payload = %+v, muốn %+v", pusher.pushes[0].payload, want)
	}
	if len(sender.sent) != 1 || len(sender.sent[0].UserIDs) != 2 || sender.sent[0].NotificationType != "payment_success" ||
		*sender.sent[0].ReferenceType != "order" || *sender.sent[0].ReferenceID != ref {
		t.Fatalf("thông báo = %+v", sender.sent)
	}
}

func TestPaymentCompletionNotifier_CoinPurchaseHasNoOrderID(t *testing.T) {
	pusher := &fakePaymentPusher{}
	NewPaymentCompletionNotifier(pusher, nil).Notify(PaymentCompleted{Kind: PaymentKindCoinPurchase, ReferenceID: uuid.New(),
		Amount: decimal.NewFromInt(10000), Recipients: []uuid.UUID{uuid.New()}})
	if len(pusher.pushes) != 1 || pusher.pushes[0].payload.OrderID != "" || pusher.pushes[0].payload.PaidAt != "" {
		t.Fatalf("payload = %+v", pusher.pushes)
	}
}

func TestPaymentCompletionNotifier_NilAndFailuresAreHarmless(t *testing.T) {
	var none *PaymentCompletionNotifier
	none.Notify(PaymentCompleted{Recipients: []uuid.UUID{uuid.New()}}) // không panic

	sender := &fakeNotificationSender{err: errors.New("db down")}
	pusher := &fakePaymentPusher{}
	NewPaymentCompletionNotifier(pusher, sender).Notify(PaymentCompleted{Kind: PaymentKindOrder, ReferenceID: uuid.New(), Recipients: []uuid.UUID{uuid.New()}})
	if len(pusher.pushes) != 1 {
		t.Fatal("lỗi tạo thông báo không được chặn sự kiện socket")
	}

	NewPaymentCompletionNotifier(pusher, sender).Notify(PaymentCompleted{Kind: PaymentKindOrder, Recipients: []uuid.UUID{uuid.Nil}})
	if len(sender.sent) != 1 {
		t.Fatal("không người nhận hợp lệ thì không được tạo thông báo")
	}
}

func TestFormatVND(t *testing.T) {
	for in, want := range map[int64]string{0: "0đ", 999: "999đ", 1000: "1.000đ", 499000: "499.000đ", 1499000: "1.499.000đ", -2500: "-2.500đ"} {
		if got := formatVND(decimal.NewFromInt(in)); got != want {
			t.Fatalf("formatVND(%d) = %q, muốn %q", in, got, want)
		}
	}
}
