package service

// Thanh toán QR báo realtime: mọi đường làm một khoản chuyển sang "hoàn tất" (web hỏi trạng thái, nút "Tôi đã chuyển
// khoản", job đối chiếu nền) phải đẩy socket payment_status và tạo đúng MỘT thông báo in-app payment_success cho chủ
// đơn (và phụ huynh trả hộ), kể cả khi người dùng đã đóng hộp thoại. Job nền xét đơn đã báo chuyển khoản trước, và quét
// cả lượt mua xu đang chờ. Postgres THẬT (schema tạm như các test thanh toán khác).

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

type pushedPaymentStatus struct {
	user    uuid.UUID
	payload PaymentStatusEvent
}

// fakePaymentPusher ghi lại các sự kiện payment_status thay cho socket.Notifier.
type fakePaymentPusher struct {
	mu     sync.Mutex
	pushes []pushedPaymentStatus
}

func (p *fakePaymentPusher) SendPaymentStatus(userID uuid.UUID, payload interface{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pushes = append(p.pushes, pushedPaymentStatus{user: userID, payload: payload.(PaymentStatusEvent)})
}

// to trả các sự kiện đã đẩy cho user về khoản ref.
func (p *fakePaymentPusher) to(user, ref uuid.UUID) []PaymentStatusEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []PaymentStatusEvent
	for _, e := range p.pushes {
		if e.user == user && e.payload.ReferenceID == ref.String() {
			out = append(out, e.payload)
		}
	}
	return out
}

func (f *orderFixture) completionNotifier() (*PaymentCompletionNotifier, *fakePaymentPusher) {
	pusher := &fakePaymentPusher{}
	notifications := NewNotificationService(repository.NewNotificationRepository(f.db), socket.NewNotifier(socket.NewHub()))
	return NewPaymentCompletionNotifier(pusher, notifications), pusher
}

// paymentSuccessNotices — thông báo payment_success của user về khoản ref.
func (f *orderFixture) paymentSuccessNotices(user, ref uuid.UUID, refType string) []model.Notification {
	f.t.Helper()
	var rows []model.Notification
	if err := f.db.Where("user_id = ? AND notification_type = ? AND reference_type = ? AND reference_id = ?",
		user, "payment_success", refType, ref).Find(&rows).Error; err != nil {
		f.t.Fatalf("đọc thông báo: %v", err)
	}
	return rows
}

func uniqueCode(prefix string) string { return prefix + "-" + uuid.NewString()[:8] }

// assertOrderCompletionAnnounced: đúng một sự kiện socket "completed" và đúng một thông báo cho user.
func assertOrderCompletionAnnounced(t *testing.T, f *orderFixture, pusher *fakePaymentPusher, user, orderID uuid.UUID) {
	t.Helper()
	events := pusher.to(user, orderID)
	if len(events) != 1 {
		t.Fatalf("user %s nhận %d sự kiện payment_status cho đơn, muốn 1: %+v", user, len(events), events)
	}
	ev := events[0]
	if ev.Status != "completed" || ev.ReferenceType != PaymentKindOrder || ev.OrderID != orderID.String() || ev.PaidAt == "" {
		t.Fatalf("payload = %+v, muốn completed/order/order_id/paid_at", ev)
	}
	if !decimal.RequireFromString(ev.Amount).Equal(decimal.NewFromInt(499000)) {
		t.Fatalf("amount = %s, muốn 499000", ev.Amount)
	}
	notices := f.paymentSuccessNotices(user, orderID, PaymentKindOrder)
	if len(notices) != 1 {
		t.Fatalf("user %s có %d thông báo payment_success, muốn 1", user, len(notices))
	}
	if notices[0].Title == "" || notices[0].Content == "" {
		t.Fatalf("thông báo thiếu tiêu đề/nội dung: %+v", notices[0])
	}
}

// Web hỏi trạng thái (CheckAndProcessPayment) làm đơn hoàn tất: báo đúng một lần; hỏi lại khi đã hoàn tất không báo nữa.
func caseTestPaymentNotify_PollCompletionAnnouncedOnce(t *testing.T, f *orderFixture) {
	student := f.user()
	code := uniqueCode("RT-POLL")
	orderID := f.l9Processing(student, "RT poll", code, time.Hour)
	pay := f.paymentServiceWith(&l9CodeBank{results: map[string]*grpc.CheckTransactionResult{code: l9Paid(code)}}, nil)
	notifier, pusher := f.completionNotifier()
	pay.SetCompletionNotifier(notifier)

	for i := 0; i < 2; i++ {
		resp, err := pay.CheckAndProcessPayment(context.Background(), orderID, student, false)
		if err != nil || resp.Status != "completed" {
			t.Fatalf("lần %d: resp=%+v err=%v, muốn completed", i+1, resp, err)
		}
	}
	assertOrderCompletionAnnounced(t, f, pusher, student, orderID)
}

// Nút "Tôi đã chuyển khoản" (ConfirmTransferAndCheck) cũng báo.
func caseTestPaymentNotify_ConfirmTransferAnnounced(t *testing.T, f *orderFixture) {
	student := f.user()
	code := uniqueCode("RT-BTN")
	orderID := f.l9Processing(student, "RT nút", code, time.Hour)
	pay := f.paymentServiceWith(&l9CodeBank{results: map[string]*grpc.CheckTransactionResult{code: l9Paid(code)}}, nil)
	notifier, pusher := f.completionNotifier()
	pay.SetCompletionNotifier(notifier)

	if resp, err := pay.ConfirmTransferAndCheck(context.Background(), orderID, student, false); err != nil || resp.Status != "completed" {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	assertOrderCompletionAnnounced(t, f, pusher, student, orderID)
}

// Người dùng đã đóng hộp thoại: job nền hoàn tất đơn và vẫn báo cho học viên lẫn phụ huynh đã trả hộ.
func caseTestPaymentNotify_SweepCompletionReachesStudentAndParentPayer(t *testing.T, f *orderFixture) {
	f.parkExistingOrders()
	student, parent := f.user(), f.user()
	code := uniqueCode("RT-JOB")
	orderID := f.l9Processing(student, "RT job", code, time.Hour)
	recordParentPayer(repository.NewOrderStatusHistoryRepository(f.db), orderID, parent, "processing", "issued the transfer code")
	pay := f.paymentServiceWith(&l9CodeBank{results: map[string]*grpc.CheckTransactionResult{code: l9Paid(code)}}, nil)
	notifier, pusher := f.completionNotifier()
	pay.SetCompletionNotifier(notifier)

	if err := pay.RunReconcileSweep(context.Background()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if got := f.orderStatus(orderID); got != "completed" {
		t.Fatalf("status = %s, muốn completed", got)
	}
	assertOrderCompletionAnnounced(t, f, pusher, student, orderID)
	assertOrderCompletionAnnounced(t, f, pusher, parent, orderID)

	// Lượt sau không báo lại.
	if err := pay.RunReconcileSweep(context.Background()); err != nil {
		t.Fatalf("sweep lần 2: %v", err)
	}
	assertOrderCompletionAnnounced(t, f, pusher, student, orderID)
}

// Đơn chờ chưa thanh toán thì không báo gì.
func caseTestPaymentNotify_UnpaidOrderStaysSilent(t *testing.T, f *orderFixture) {
	student := f.user()
	orderID := f.l9Processing(student, "RT chưa trả", uniqueCode("RT-NONE"), time.Hour)
	pay := f.paymentServiceWith(&l9CodeBank{}, nil)
	notifier, pusher := f.completionNotifier()
	pay.SetCompletionNotifier(notifier)

	if resp, err := pay.CheckAndProcessPayment(context.Background(), orderID, student, false); err != nil || resp.Status == "completed" {
		t.Fatalf("resp=%+v err=%v, muốn chưa hoàn tất", resp, err)
	}
	if n := len(pusher.to(student, orderID)); n != 0 {
		t.Fatalf("đẩy %d sự kiện cho đơn chưa trả", n)
	}
	if n := len(f.paymentSuccessNotices(student, orderID, PaymentKindOrder)); n != 0 {
		t.Fatalf("tạo %d thông báo cho đơn chưa trả", n)
	}
}

// Job nền xét đơn đã bấm "Tôi đã chuyển khoản" trước đơn cũ hơn chưa bấm.
func caseTestReconcileSweep_TransferReportedOrdersFirst(t *testing.T, f *orderFixture) {
	f.parkExistingOrders()
	student := f.user()
	older, reported := uniqueCode("RT-OLD"), uniqueCode("RT-REP")
	f.l9Processing(student, "RT cũ chưa báo", older, 3*time.Hour)
	reportedID := f.l9Processing(student, "RT mới đã báo", reported, time.Hour)
	f.exec("UPDATE orders SET transfer_reported_at = now() WHERE id = ?", reportedID)
	bank := &l9CodeBank{}
	pay := f.paymentServiceWith(bank, nil)

	if _, err := pay.ReconcileSweep(context.Background(), time.Now()); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	asked := bank.takeAsked()
	if len(asked) < 2 || asked[0] != reported || asked[1] != older {
		t.Fatalf("thứ tự hỏi %v, muốn đơn đã báo chuyển khoản (%s) trước đơn cũ (%s)", asked, reported, older)
	}
}

// Lượt mua xu: người dùng bấm kiểm tra hoặc job nền (đã đóng hộp thoại) đều hoàn tất và báo đúng một lần.
func caseTestPaymentNotify_CoinPurchaseVerifyAndSweep(t *testing.T, f *orderFixture) {
	ctx := context.Background()
	pkg := model.CoinPackage{Name: "RT xu " + uuid.NewString()[:6], CoinAmount: 50, BonusAmount: 5, Price: decimal.NewFromInt(10000), Currency: "VND", IsActive: true}
	if err := f.db.Create(&pkg).Error; err != nil {
		t.Fatal(err)
	}
	bank := &l9CodeBank{results: map[string]*grpc.CheckTransactionResult{}}
	coin := NewCoinService(repository.NewCoinWalletRepository(f.db), repository.NewCoinTransactionRepository(f.db),
		repository.NewCoinPackageRepository(f.db), repository.NewCoinPurchaseRepository(f.db), bank)
	notifier, pusher := f.completionNotifier()
	coin.SetCompletionNotifier(notifier)

	paid := func(p *dto.CoinPurchaseResponse) {
		var stored model.CoinPurchase
		if err := f.db.First(&stored, "id = ?", p.ID).Error; err != nil {
			t.Fatal(err)
		}
		ref := *stored.PaymentReference
		bank.mu.Lock()
		bank.results[ref] = &grpc.CheckTransactionResult{Found: true, Status: "success", TransactionID: "RT-COIN-" + ref, Amount: "10000"}
		bank.mu.Unlock()
	}
	announced := func(user uuid.UUID, purchaseID uuid.UUID) {
		t.Helper()
		events := pusher.to(user, purchaseID)
		if len(events) != 1 || events[0].ReferenceType != PaymentKindCoinPurchase || events[0].Status != "completed" || events[0].OrderID != "" {
			t.Fatalf("sự kiện xu = %+v, muốn đúng 1 coin_purchase completed", events)
		}
		if n := len(f.paymentSuccessNotices(user, purchaseID, PaymentKindCoinPurchase)); n != 1 {
			t.Fatalf("%d thông báo nạp xu, muốn 1", n)
		}
	}

	// 1) Người dùng bấm kiểm tra.
	buyer := f.user()
	p1, err := coin.CreatePurchase(ctx, buyer, dto.CreateCoinPurchaseRequest{PackageID: pkg.ID, PaymentMethod: "bank_transfer"})
	if err != nil {
		t.Fatal(err)
	}
	paid(p1)
	for i := 0; i < 2; i++ {
		if out, err := coin.VerifyPurchase(ctx, buyer, p1.ID); err != nil || out.Status != string(model.CoinPurchaseCompleted) {
			t.Fatalf("verify lần %d: out=%+v err=%v", i+1, out, err)
		}
	}
	announced(buyer, p1.ID)

	// 2) Đã đóng hộp thoại: job đối chiếu (qua PaymentService) hoàn tất lượt mua xu đang chờ.
	closer := f.user()
	p2, err := coin.CreatePurchase(ctx, closer, dto.CreateCoinPurchaseRequest{PackageID: pkg.ID, PaymentMethod: "bank_transfer"})
	if err != nil {
		t.Fatal(err)
	}
	unpaid := f.user()
	p3, err := coin.CreatePurchase(ctx, unpaid, dto.CreateCoinPurchaseRequest{PackageID: pkg.ID, PaymentMethod: "bank_transfer"})
	if err != nil {
		t.Fatal(err)
	}
	paid(p2)
	pay := f.paymentServiceWith(bank, nil)
	pay.SetCoinSweep(coin.ReconcilePendingPurchases)
	if err := pay.RunReconcileSweep(ctx); err != nil {
		t.Fatalf("sweep: %v", err)
	}
	var stored model.CoinPurchase
	if err := f.db.First(&stored, "id = ?", p2.ID).Error; err != nil || stored.Status != model.CoinPurchaseCompleted {
		t.Fatalf("lượt mua đã chuyển khoản: status=%s err=%v, muốn COMPLETED", stored.Status, err)
	}
	announced(closer, p2.ID)
	var unpaidStored model.CoinPurchase
	if err := f.db.First(&unpaidStored, "id = ?", p3.ID).Error; err != nil || unpaidStored.Status != model.CoinPurchasePending {
		t.Fatalf("lượt mua chưa chuyển: status=%s err=%v, muốn vẫn PENDING", unpaidStored.Status, err)
	}
	if n := len(pusher.to(unpaid, p3.ID)); n != 0 {
		t.Fatalf("báo %d lần cho lượt chưa chuyển", n)
	}
}

func TestPaymentCompletionNotify(t *testing.T) {
	root := newOrderFixture(t)
	cases := []struct {
		name string
		fn   func(*testing.T, *orderFixture)
	}{
		{"PollCompletionAnnouncedOnce", caseTestPaymentNotify_PollCompletionAnnouncedOnce},
		{"ConfirmTransferAnnounced", caseTestPaymentNotify_ConfirmTransferAnnounced},
		{"SweepCompletionReachesStudentAndParentPayer", caseTestPaymentNotify_SweepCompletionReachesStudentAndParentPayer},
		{"UnpaidOrderStaysSilent", caseTestPaymentNotify_UnpaidOrderStaysSilent},
		{"ReconcileSweep_TransferReportedOrdersFirst", caseTestReconcileSweep_TransferReportedOrdersFirst},
		{"CoinPurchaseVerifyAndSweep", caseTestPaymentNotify_CoinPurchaseVerifyAndSweep},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) { c.fn(t, root.forT(t)) })
	}
}
