package service

// Discord #8 (học phí phụ huynh = trả hộ đơn của con), Postgres thật qua schema tạm. OrderService/PaymentService THẬT:
// route mới không có luồng thanh toán riêng nên test phải đi qua đúng code thanh toán của học viên.

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type tuitionFx struct {
	*parentLinkFixture
	orders *OrderService
	svc    *ParentTuitionService
	parent model.User
	child  model.User
}

func newTuitionFx(t *testing.T) *tuitionFx {
	t.Helper()
	pf := newParentLinkFixture(t)
	db := pf.db
	orders := NewOrderService(repository.NewOrderRepository(db), repository.NewOrderItemRepository(db), repository.NewCourseRepository(db),
		repository.NewCartItemRepository(db), nil, nil)
	payments := NewPaymentService(repository.NewOrderRepository(db), repository.NewOrderStatusHistoryRepository(db),
		repository.NewEnrollmentRepository(db), nil, nil, nil)
	f := &tuitionFx{parentLinkFixture: pf, orders: orders,
		svc:    NewParentTuitionService(repository.NewParentStudentRepository(db), repository.NewUserRepository(db), orders, payments, repository.NewOrderStatusHistoryRepository(db)),
		parent: pf.user("p", "PARENT"), child: pf.user("c", "STUDENT")}
	f.link(f.parent, f.child, true)
	return f
}

func (f *tuitionFx) link(parent, child model.User, canPay bool) {
	f.t.Helper()
	rel := model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: child.ID, Status: model.ParentStudentStatusActive}
	if err := f.db.Create(&rel).Error; err != nil {
		f.t.Fatal(err)
	}
	// default:true của GORM bỏ qua false khi Create.
	if err := f.db.Model(&rel).Update("can_make_payments", canPay).Error; err != nil {
		f.t.Fatal(err)
	}
}

// orderFor: con (owner) tự tạo đơn mua một khoá 500.000đ, như trên web.
func (f *tuitionFx) orderFor(owner model.User) *dto.OrderResponse {
	f.t.Helper()
	teacher := f.user("t", "TEACHER")
	s := uuid.NewString()[:8]
	c := model.Course{InstructorID: teacher.ID, Title: "Toán lớp 9 " + s, Slug: "tuition-" + s, Price: decimal.NewFromInt(500000), Status: model.CourseStatusPublished}
	if err := f.db.Create(&c).Error; err != nil {
		f.t.Fatal(err)
	}
	o, err := f.orders.CreateOrder(context.Background(), owner.ID, buyNow(c.ID))
	if err != nil {
		f.t.Fatalf("CreateOrder: %v", err)
	}
	return o
}

func TestParentTuition_LinkCheckedBeforeOrder(t *testing.T) {
	f := newTuitionFx(t)
	ctx := context.Background()
	order := f.orderFor(f.child)
	stranger := f.user("x", "PARENT")

	// Chưa liên kết: 403 kể cả với đơn có thật hay id bịa (không dò được đơn qua route phụ huynh).
	_, err := f.svc.ListChildOrders(ctx, stranger.ID, f.child.ID, 1, 10, "")
	wantKnown(t, err, 403, childNotLinkedCode)
	_, err = f.svc.GetChildOrder(ctx, stranger.ID, f.child.ID, order.ID)
	wantKnown(t, err, 403, childNotLinkedCode)
	_, err = f.svc.CreatePaymentIntent(ctx, stranger.ID, f.child.ID, uuid.New(), "qr_transfer")
	wantKnown(t, err, 403, childNotLinkedCode)

	// Con tắt quyền thanh toán của phụ huynh này.
	noPay := f.user("np", "PARENT")
	f.link(noPay, f.child, false)
	_, err = f.svc.GetChildOrder(ctx, noPay.ID, f.child.ID, order.ID)
	wantKnown(t, err, 403, childPermissionDeniedCode)
}

func TestParentTuition_OrderNotOfChildIs404(t *testing.T) {
	f := newTuitionFx(t)
	ctx := context.Background()
	other := f.user("o", "STUDENT")
	foreign := f.orderFor(other)

	for name, call := range map[string]func(uuid.UUID) error{
		"get": func(id uuid.UUID) error { _, err := f.svc.GetChildOrder(ctx, f.parent.ID, f.child.ID, id); return err },
		"intent": func(id uuid.UUID) error {
			_, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, id, "qr_transfer")
			return err
		},
		"status": func(id uuid.UUID) error {
			_, err := f.svc.GetPaymentStatus(ctx, f.parent.ID, f.child.ID, id)
			return err
		},
		"receipt": func(id uuid.UUID) error { _, err := f.svc.Receipt(ctx, f.parent.ID, f.child.ID, id); return err },
	} {
		for label, id := range map[string]uuid.UUID{"đơn của học sinh khác": foreign.ID, "id không tồn tại": uuid.New()} {
			err := call(id)
			var known *apperr.KnownError
			if !errors.As(err, &known) || known.Status != 404 || known.Code != apperr.NotFoundCode {
				t.Errorf("%s / %s: %v, muốn 404 ERR_NOT_FOUND", name, label, err)
			}
		}
	}
	// Đơn của học sinh khác không bị đổi trạng thái.
	var st string
	f.db.Model(&model.Order{}).Where("id = ?", foreign.ID).Pluck("status", &st)
	if st != "pending" {
		t.Fatalf("đơn của người khác bị đổi thành %q", st)
	}
}

func TestParentTuition_PayOnBehalfUsesChildOrderFlow(t *testing.T) {
	f := newTuitionFx(t)
	ctx := context.Background()
	order := f.orderFor(f.child)

	list, err := f.svc.ListChildOrders(ctx, f.parent.ID, f.child.ID, 1, 10, "")
	if err != nil || len(list.Orders) != 1 || list.Orders[0].ID != order.ID || list.Orders[0].PaymentState != dto.PaymentStatePending {
		t.Fatalf("ListChildOrders = %+v, %v; muốn đúng 1 đơn của con, payment_state pending", list, err)
	}

	intent, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, order.ID, "qr_transfer")
	if err != nil || intent.PaymentCode == "" || !intent.Amount.Equal(decimal.NewFromInt(500000)) {
		t.Fatalf("CreatePaymentIntent = %+v, %v", intent, err)
	}
	var saved model.Order
	if err := f.db.First(&saved, "id = ?", order.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Status != "processing" || saved.PaymentCode == nil || *saved.PaymentCode != intent.PaymentCode || saved.UserID != f.child.ID {
		t.Fatalf("đơn sau khi PH mở phiên: status=%s code=%v owner=%s; muốn processing, mã vừa cấp, chủ đơn vẫn là con", saved.Status, saved.PaymentCode, saved.UserID)
	}
	again, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, order.ID, "qr_transfer")
	if err != nil || again.PaymentCode != intent.PaymentCode {
		t.Fatalf("mở lại phiên khi mã còn hạn phải trả cùng mã: %+v, %v", again, err)
	}

	// Đã thanh toán (giả lập đối soát xong): trạng thái success, mở phiên mới bị 409 ERR_ORDER_ALREADY_PAID như học viên.
	paidAt := time.Now()
	if err := f.db.Model(&model.Order{}).Where("id = ?", order.ID).Updates(map[string]any{"status": "completed", "paid_at": paidAt}).Error; err != nil {
		t.Fatal(err)
	}
	st, err := f.svc.GetPaymentStatus(ctx, f.parent.ID, f.child.ID, order.ID)
	if err != nil || st.PaymentState != dto.PaymentStateSuccess {
		t.Fatalf("GetPaymentStatus = %+v, %v; muốn success", st, err)
	}
	if _, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, order.ID, "qr_transfer"); !errors.Is(err, ErrPaymentAlreadyDone) {
		t.Fatalf("mở phiên cho đơn đã trả: %v, muốn ErrPaymentAlreadyDone", err)
	}
}

func TestParentTuition_ReceiptOnlyForCompletedOrder(t *testing.T) {
	f := newTuitionFx(t)
	ctx := context.Background()
	order := f.orderFor(f.child)

	_, err := f.svc.Receipt(ctx, f.parent.ID, f.child.ID, order.ID)
	wantKnown(t, err, 409, ErrReceiptNotAvailableCode)

	if err := f.db.Model(&model.Order{}).Where("id = ?", order.ID).Updates(map[string]any{"status": "completed", "paid_at": time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	file, err := f.svc.Receipt(ctx, f.parent.ID, f.child.ID, order.ID)
	if err != nil {
		t.Fatalf("Receipt: %v", err)
	}
	if !bytes.HasPrefix(file.Content, []byte("%PDF-")) || file.Filename != "bien-lai-"+order.OrderNumber+".pdf" {
		t.Fatalf("biên lai: tên %q, đầu file %q", file.Filename, file.Content[:8])
	}
}

func TestPaymentStateMapping(t *testing.T) {
	now := time.Now()
	past, future := now.Add(-time.Minute), now.Add(time.Hour)
	orderCases := []struct {
		status  string
		expires *time.Time
		want    string
	}{
		{"pending", &future, dto.PaymentStatePending}, {"processing", &future, dto.PaymentStatePending},
		{"processing", &past, dto.PaymentStateUnknown}, {"completed", nil, dto.PaymentStateSuccess},
		{"refunded", nil, dto.PaymentStateSuccess}, {"expired", nil, dto.PaymentStateFailed},
		{"cancelled", nil, dto.PaymentStateFailed}, {"failed", nil, dto.PaymentStateFailed},
	}
	for _, c := range orderCases {
		if got := orderPaymentState(&dto.OrderResponse{Status: c.status, ExpiresAt: c.expires}, now); got != c.want {
			t.Errorf("order %s (expires %v) = %s, muốn %s", c.status, c.expires, got, c.want)
		}
	}
	statusCases := []struct {
		in   dto.PaymentStatusResponse
		want string
	}{
		{dto.PaymentStatusResponse{Status: "completed"}, dto.PaymentStateSuccess},
		{dto.PaymentStatusResponse{Status: "processing", Reconciling: true}, dto.PaymentStateUnknown},
		{dto.PaymentStatusResponse{Status: "processing", BankUnavailable: true}, dto.PaymentStateUnknown},
		{dto.PaymentStatusResponse{Status: "processing"}, dto.PaymentStatePending},
		{dto.PaymentStatusResponse{Status: "expired", LatePaymentReceived: true}, dto.PaymentStateFailed},
	}
	for _, c := range statusCases {
		if got := statusPaymentState(&c.in); got != c.want {
			t.Errorf("status %+v = %s, muốn %s", c.in, got, c.want)
		}
	}
}

// Biên lai chỉ ghi phụ huynh là người trả khi phụ huynh cấp mã chuyển khoản hoặc báo đã chuyển khoản. Con tự cấp mã
// rồi phụ huynh mở lại (nhận mã cũ) thì KHÔNG ghi; phụ huynh báo chuyển khoản sau đó thì ghi.
func TestParentTuition_PayerRecordedOnlyWhenParentActs(t *testing.T) {
	f := newTuitionFx(t)
	ctx := context.Background()
	history := repository.NewOrderStatusHistoryRepository(f.db)

	byParent := f.orderFor(f.child)
	if _, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, byParent.ID, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, byParent.ID, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	payer, found, err := parentPayerOf(history, byParent.ID, nil)
	if err != nil || !found || payer != f.parent.ID {
		t.Fatalf("PH cấp mã: payer=%s found=%v err=%v, muốn đúng phụ huynh", payer, found, err)
	}
	var markers int64
	f.db.Model(&model.OrderStatusHistory{}).Where("order_id = ? AND to_status = ?", byParent.ID, parentPayerHistoryStatus).Count(&markers)
	if markers != 1 {
		t.Fatalf("mở lại phiên ghi thêm marker: %d dòng, muốn 1", markers)
	}

	byChild := f.orderFor(f.child)
	payments := NewPaymentService(repository.NewOrderRepository(f.db), history, repository.NewEnrollmentRepository(f.db), nil, nil, nil)
	if _, err := payments.CreatePaymentIntent(ctx, f.child.ID, byChild.ID, false, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, byChild.ID, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := parentPayerOf(history, byChild.ID, nil); found {
		t.Fatal("con tự cấp mã mà biên lai lại ghi phụ huynh là người trả")
	}
	if _, err := f.svc.ConfirmTransfer(ctx, f.parent.ID, f.child.ID, byChild.ID); err != nil {
		t.Fatalf("ConfirmTransfer: %v", err)
	}
	if payer, found, _ := parentPayerOf(history, byChild.ID, nil); !found || payer != f.parent.ID {
		t.Fatal("phụ huynh báo đã chuyển khoản mà không được ghi là người trả")
	}
}
