package service

// Phụ huynh mua khoá cho con (POST /parent/children/:id/orders), Postgres thật qua schema tạm. OrderService,
// PaymentService, ClassSelectionService và VoucherService THẬT: đơn đi qua đúng luồng thanh toán/ghi danh của học viên.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

type parentBuyFx struct {
	*csFixture
	pusher   *fakePaymentPusher
	vouchers *VoucherService
	tuition  *ParentTuitionService
	parent   model.User
	child    model.User
	teacher  model.User
}

func newParentBuyFx(t *testing.T) *parentBuyFx {
	t.Helper()
	cs := newCSFixture(t)
	db := cs.db
	vs := NewVoucherService(repository.NewVoucherRepository(db), repository.NewUserRepository(db))
	orders := NewOrderService(repository.NewOrderRepository(db), repository.NewOrderItemRepository(db),
		repository.NewCourseRepository(db), repository.NewCartItemRepository(db), repository.NewIdempotencyKeyRepository(db), vs)
	orders.SetClassSelection(cs.sel)
	cs.orders = orders
	tuition := NewParentTuitionService(repository.NewParentStudentRepository(db), repository.NewUserRepository(db),
		orders, cs.payments, repository.NewOrderStatusHistoryRepository(db))
	tuition.SetPurchase(orders, cs.sel, repository.NewStudentScheduleClashRepository(db))
	// Cùng kênh báo hoàn tất như app (payment_completion_wiring.go): socket giả + thông báo in-app thật.
	pusher := &fakePaymentPusher{}
	notifier := NewPaymentCompletionNotifier(pusher, NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub())))
	cs.payments.SetCompletionNotifier(notifier)
	orders.SetCompletionNotifier(notifier)
	f := &parentBuyFx{csFixture: cs, pusher: pusher, vouchers: vs, tuition: tuition,
		parent: cs.user("parent"), child: cs.user("child"), teacher: cs.user("teacher")}
	f.link(f.parent, f.child, model.ParentStudentStatusActive, true)
	return f
}

func (f *parentBuyFx) link(parent, child model.User, status string, canPay bool) {
	f.t.Helper()
	rel := model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: child.ID, Status: status}
	mustCreate(f.t, f.db, &rel)
	if err := f.db.Model(&rel).Update("can_make_payments", canPay).Error; err != nil { // default:true bỏ qua false
		f.t.Fatal(err)
	}
}

func (f *parentBuyFx) buy(parent model.User, key string, courseID uuid.UUID, picks ...dto.ClassSelectionDTO) (*dto.ParentChildOrderDTO, error) {
	return f.buyWith(parent, key, "", courseID, picks...)
}

func (f *parentBuyFx) buyWith(parent model.User, key, coupon string, courseID uuid.UUID, picks ...dto.ClassSelectionDTO) (*dto.ParentChildOrderDTO, error) {
	return f.tuition.CreateChildOrder(context.Background(), parent.ID, f.child.ID, key, dto.ParentChildOrderRequest{
		CourseIDs: []string{courseID.String()}, ClassSelections: picks, CouponCode: coupon,
	})
}

func (f *parentBuyFx) mustBuy(courseID uuid.UUID, picks ...dto.ClassSelectionDTO) *dto.ParentChildOrderDTO {
	f.t.Helper()
	o, err := f.buy(f.parent, uuid.NewString(), courseID, picks...)
	if err != nil {
		f.t.Fatalf("CreateChildOrder: %v", err)
	}
	return o
}

func (f *parentBuyFx) paymentNotices(userID uuid.UUID) []model.Notification {
	f.t.Helper()
	var out []model.Notification
	if err := f.db.Where("user_id = ? AND notification_type = 'payment_success'", userID).Order("created_at").Find(&out).Error; err != nil {
		f.t.Fatal(err)
	}
	return out
}

func TestParentBuy_RequiresActiveLinkAndPaymentPermission_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	course := f.course(f.teacher, "Toán 9", 500000)

	stranger := f.user("stranger")
	_, err := f.buy(stranger, uuid.NewString(), course.ID)
	wantKnown(t, err, 403, childNotLinkedCode)

	noPay := f.user("nopay")
	f.link(noPay, f.child, model.ParentStudentStatusActive, false)
	_, err = f.buy(noPay, uuid.NewString(), course.ID)
	wantKnown(t, err, 403, childPermissionDeniedCode)

	revoked := f.user("revoked")
	f.link(revoked, f.child, "revoked", true)
	_, err = f.buy(revoked, uuid.NewString(), course.ID)
	wantKnown(t, err, 403, childNotLinkedCode)

	if n := f.orderCount(f.child); n != 0 {
		t.Fatalf("con có %d đơn, muốn 0 (không tạo đơn khi bị từ chối)", n)
	}
}

func TestParentBuy_PaidSelfPaced_ChildOwnsOrderAndIsEnrolled_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()
	course := f.course(f.teacher, "Toán 9 nâng cao", 500000)

	order := f.mustBuy(course.ID)
	var saved model.Order
	if err := f.db.First(&saved, "id = ?", order.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.UserID != f.child.ID || saved.BeneficiaryUserID != f.child.ID || saved.BuyerID != f.parent.ID || saved.Status != "pending" {
		t.Fatalf("đơn: user=%s beneficiary=%s buyer=%s status=%s; muốn con/con/phụ huynh/pending",
			saved.UserID, saved.BeneficiaryUserID, saved.BuyerID, saved.Status)
	}
	if !order.PurchasedByParent || order.PurchaserID != f.parent.ID || order.PaymentState != dto.PaymentStatePending {
		t.Fatalf("response: %+v; muốn purchased_by_parent, buyer = phụ huynh, pending", order)
	}

	// Đơn hiện ở "Đơn hàng của tôi" của con và tab Học phí của phụ huynh; chi tiết có tên người mua.
	mine, err := f.orders.GetUserOrders(ctx, f.child.ID, 1, 10, "")
	if err != nil || len(mine.Orders) != 1 || !mine.Orders[0].PurchasedByParent {
		t.Fatalf("đơn của con = %+v, %v", mine, err)
	}
	detail, err := f.tuition.GetChildOrder(ctx, f.parent.ID, f.child.ID, order.ID)
	if err != nil || detail.PurchasedBy == nil || detail.PurchasedBy.ID != f.parent.ID || detail.Buyer == nil || detail.Buyer.ID != f.child.ID {
		t.Fatalf("chi tiết = %+v, %v; muốn purchased_by = phụ huynh, buyer (học viên) = con", detail, err)
	}

	// Thanh toán bằng route trả hộ sẵn có, rồi tiền về (đối soát): con được ghi danh, phụ huynh thì không.
	if _, err := f.tuition.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, order.ID, "qr_transfer"); err != nil {
		t.Fatalf("CreatePaymentIntent: %v", err)
	}
	f.pay(order.ID)
	if !f.enrolled(course, f.child) || f.enrolled(course, f.parent) {
		t.Fatalf("ghi danh: con=%v phụ huynh=%v; muốn chỉ con", f.enrolled(course, f.child), f.enrolled(course, f.parent))
	}

	childNotes, parentNotes := f.paymentNotices(f.child.ID), f.paymentNotices(f.parent.ID)
	if len(childNotes) != 1 || len(parentNotes) != 1 {
		t.Fatalf("thông báo: con %d, phụ huynh %d; muốn 1 và 1", len(childNotes), len(parentNotes))
	}
	wantContent(t, childNotes[0], f.parent.UserName, "Toán 9 nâng cao", "cho bạn")
	wantContent(t, parentNotes[0], saved.OrderNumber, f.child.UserName, "Toán 9 nâng cao")
	var data map[string]any
	if err := json.Unmarshal(parentNotes[0].Data, &data); err != nil || data["child_id"] != f.child.ID.String() {
		t.Errorf("data thông báo phụ huynh = %s, muốn child_id để mở trang của con", parentNotes[0].Data)
	}

	// Biên lai: có sau khi trả xong (người mua = phụ huynh, học viên = con là dữ liệu của receipt.Data).
	if _, err := f.tuition.Receipt(ctx, f.parent.ID, f.child.ID, order.ID); err != nil {
		t.Fatalf("Receipt: %v", err)
	}
}

func TestParentBuy_CohortNeedsClassAndPlacesChild_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	course := f.course(f.teacher, "Python theo lớp", 400000)
	class := f.class(course, "Lớp tối thứ 3", withMax(10))

	_, err := f.buy(f.parent, uuid.NewString(), course.ID)
	wantKnown(t, err, 400, ClassRequiredCode)

	full := f.class(course, "Lớp đầy", withMax(1))
	f.seat(full, 1)
	_, err = f.buy(f.parent, uuid.NewString(), course.ID, pick(course.ID, full.ID))
	wantKnown(t, err, 409, ClassFullCode)

	order := f.mustBuy(course.ID, pick(course.ID, class.ID))
	f.pay(order.ID)
	if !f.enrolled(course, f.child) || !f.inClass(class, f.child) || f.inClass(class, f.parent) {
		t.Fatalf("con ghi danh=%v vào lớp=%v; phụ huynh vào lớp=%v", f.enrolled(course, f.child), f.inClass(class, f.child), f.inClass(class, f.parent))
	}
}

func TestParentBuy_ScheduleClashWithChildsClass_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	// Con đang học lớp A (thứ 2, 19:00–21:00) của một khoá theo lớp đã ghi danh.
	current := f.course(f.teacher, "Khoá đang học", 300000)
	classA := f.class(current, "Lớp A")
	mustCreate(t, f.db, &model.ClassSchedule{ClassID: classA.ID, DayOfWeek: 1, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-30)})
	mustCreate(t, f.db, &model.Enrollment{UserID: f.child.ID, CourseID: current.ID})
	mustCreate(t, f.db, &model.StudentClass{StudentID: f.child.ID, ClassID: classA.ID, Status: "active"})

	next := f.course(f.teacher, "Khoá mới", 300000)
	clashing := f.class(next, "Lớp B tối thứ 2")
	mustCreate(t, f.db, &model.ClassSchedule{ClassID: clashing.ID, DayOfWeek: 1, StartTime: "20:00", EndTime: "22:00", EffectiveFrom: *dayVN(1)})
	other := f.class(next, "Lớp C tối thứ 3")
	mustCreate(t, f.db, &model.ClassSchedule{ClassID: other.ID, DayOfWeek: 2, StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(1)})

	_, err := f.buy(f.parent, uuid.NewString(), next.ID, pick(next.ID, clashing.ID))
	wantKnown(t, err, 409, ScheduleConflictCode)
	if !strings.Contains(err.Error(), "Lớp A") {
		t.Errorf("lỗi trùng lịch = %q, muốn nêu lớp con đang học", err.Error())
	}

	// Buổi cụ thể (ngoài lịch lặp) trùng ngày giờ cũng bị chặn.
	adhoc := f.class(next, "Lớp D học bù")
	mustCreate(t, f.db, &model.ClassSession{ClassID: classA.ID, SessionNumber: 1, Date: *dayVN(3), StartTime: "08:00", EndTime: "10:00"})
	mustCreate(t, f.db, &model.ClassSession{ClassID: adhoc.ID, SessionNumber: 1, Date: *dayVN(3), StartTime: "09:00", EndTime: "11:00"})
	_, err = f.buy(f.parent, uuid.NewString(), next.ID, pick(next.ID, adhoc.ID))
	wantKnown(t, err, 409, ScheduleConflictCode)

	if _, err := f.buy(f.parent, uuid.NewString(), next.ID, pick(next.ID, other.ID)); err != nil {
		t.Fatalf("lớp không trùng giờ: %v", err)
	}
}

func TestParentBuy_BlocksDuplicates_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()

	// Con đã học khoá này.
	owned := f.course(f.teacher, "Khoá đã có", 200000)
	mustCreate(t, f.db, &model.Enrollment{UserID: f.child.ID, CourseID: owned.ID})
	_, err := f.buy(f.parent, uuid.NewString(), owned.ID)
	wantKnown(t, err, 409, ChildAlreadyEnrolledCode)
	if !errors.Is(err, ErrAlreadyEnrolled) {
		t.Errorf("lỗi đã học = %v, muốn errors.Is ErrAlreadyEnrolled", err)
	}

	// Con đã tự tạo đơn chưa trả cho khoá: phụ huynh không tạo đơn thứ hai, được chỉ sang đơn đó.
	pending := f.course(f.teacher, "Khoá con đang mua", 200000)
	childOrder, err := f.buyNowWith(f.child, pending.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.buy(f.parent, uuid.NewString(), pending.ID)
	wantKnown(t, err, 409, ChildOrderOpenCode)
	if !strings.Contains(err.Error(), "tab Học phí") {
		t.Errorf("lỗi đơn mở = %q", err.Error())
	}
	_ = childOrder

	// Phụ huynh bấm mua hai lần: cùng key trả lại đúng đơn, key khác bị chặn như đơn đang mở.
	course := f.course(f.teacher, "Khoá mới", 200000)
	key := uuid.NewString()
	first, err := f.buy(f.parent, key, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.buy(f.parent, key, course.ID)
	if err != nil || again.ID != first.ID {
		t.Fatalf("gửi lại cùng key: %v / %v, muốn cùng đơn %s", again, err, first.ID)
	}
	_, err = f.buy(f.parent, uuid.NewString(), course.ID)
	wantKnown(t, err, 409, ChildOrderOpenCode)

	// Ngược lại: con tự mua khoá phụ huynh đang mua thì vẫn theo luật cũ của con (đơn mở có buyer khác không được tái dùng
	// lặng lẽ vì khác voucher/khác người trả là chuyện của con; ở đây cùng tập khoá, không voucher nên trả lại đơn đó).
	if _, err := f.orders.CreateOrder(ctx, f.child.ID, buyNow(course.ID)); err != nil && !errors.Is(err, ErrOrderInProgress) {
		t.Fatalf("con mua khoá phụ huynh đang mua: %v", err)
	}
	if n := f.orderCount(f.child); n != 2 {
		t.Fatalf("con có %d đơn, muốn 2 (đơn con tự tạo + đơn phụ huynh tạo)", n)
	}
}

func TestParentBuy_LinkRevokedMidFlow_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()
	course := f.course(f.teacher, "Khoá gỡ liên kết", 500000)

	order := f.mustBuy(course.ID)
	if _, err := f.tuition.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, order.ID, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	// Con gỡ liên kết sau khi phụ huynh đã có mã chuyển khoản.
	if err := f.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ? AND student_user_id = ?", f.parent.ID, f.child.ID).
		Update("status", "revoked").Error; err != nil {
		t.Fatal(err)
	}
	_, err := f.tuition.CreatePaymentIntent(ctx, f.parent.ID, f.child.ID, order.ID, "qr_transfer")
	wantKnown(t, err, 403, childNotLinkedCode)
	_, err = f.tuition.GetChildOrder(ctx, f.parent.ID, f.child.ID, order.ID)
	wantKnown(t, err, 403, childNotLinkedCode)
	_, err = f.buy(f.parent, uuid.NewString(), f.course(f.teacher, "Khoá khác", 100000).ID)
	wantKnown(t, err, 403, childNotLinkedCode)

	// Tiền vẫn về (mã đã cấp trước khi gỡ): con vẫn được ghi danh, đơn có dòng buyer_link_inactive cho admin.
	f.pay(order.ID)
	if !f.enrolled(course, f.child) {
		t.Fatal("tiền đã về thì con vẫn phải được ghi danh")
	}
	var marks int64
	f.db.Model(&model.OrderStatusHistory{}).Where("order_id = ? AND to_status = ?", order.ID, buyerLinkInactiveStatus).Count(&marks)
	if marks != 1 {
		t.Fatalf("dòng buyer_link_inactive = %d, muốn 1", marks)
	}
}

func TestParentBuy_VoucherLimitsAreTheChilds_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	amount := decimal.NewFromInt(50000)
	newVoucher := func(firstOnly bool, perUser int32) *model.Voucher {
		v := &model.Voucher{Code: "PB-" + uuid.NewString()[:8], Name: "PB " + uuid.NewString()[:6],
			DiscountUnit: model.DiscountUnitMoney, DiscountMethod: model.DiscountMethodFixed, DiscountAmountMoney: &amount,
			AcceptAllPaymentMethods: true, UsagePerUser: perUser, FirstOrderOnly: firstOnly}
		mustCreate(t, f.db, v)
		return v
	}
	completed := func(userID uuid.UUID, voucherID *uuid.UUID) {
		mustCreate(t, f.db, &model.Order{UserID: userID, OrderNumber: "PB-" + uuid.NewString()[:10], Subtotal: decimal.NewFromInt(100000),
			TotalAmount: decimal.NewFromInt(100000), Status: "completed", VoucherID: voucherID})
	}

	// "Đơn đầu tiên" xét trên con: phụ huynh đã mua nhiều không ảnh hưởng; con đã có đơn thành công thì không dùng được.
	first := newVoucher(true, 0)
	completed(f.parent.ID, nil)
	order, err := f.buyWith(f.parent, uuid.NewString(), first.Code, f.course(f.teacher, "Khoá 1", 300000).ID)
	if err != nil || !order.DiscountAmount.Equal(amount) {
		t.Fatalf("con chưa có đơn nào: %+v, %v; muốn giảm 50.000", order, err)
	}
	otherChild := f.user("child2")
	f.link(f.parent, otherChild, model.ParentStudentStatusActive, true)
	completed(otherChild.ID, nil)
	_, err = f.tuition.CreateChildOrder(context.Background(), f.parent.ID, otherChild.ID, uuid.NewString(), dto.ParentChildOrderRequest{
		CourseIDs: []string{f.course(f.teacher, "Khoá 2", 300000).ID.String()}, CouponCode: first.Code})
	if !errors.Is(err, ErrVoucherFirstOrderOnly) {
		t.Fatalf("con thứ hai đã có đơn thành công: %v, muốn ErrVoucherFirstOrderOnly", err)
	}

	// Giới hạn mỗi người: con đang giữ lượt duy nhất của mình (đơn chờ thanh toán dùng mã) thì phụ huynh không mua hộ bằng
	// mã đó được nữa; phụ huynh chưa từng dùng mã không làm thay đổi điều đó.
	once := newVoucher(false, 1)
	mustCreate(t, f.db, &model.Order{UserID: f.child.ID, OrderNumber: "PB-" + uuid.NewString()[:10], Subtotal: decimal.NewFromInt(100000),
		TotalAmount: decimal.NewFromInt(50000), DiscountAmount: amount, Status: "pending", VoucherID: &once.ID})
	_, err = f.buyWith(f.parent, uuid.NewString(), once.Code, f.course(f.teacher, "Khoá 3", 300000).ID)
	if !errors.Is(err, ErrVoucherPerUserLimitExceeded) {
		t.Fatalf("con đã dùng hết lượt: %v, muốn ErrVoucherPerUserLimitExceeded", err)
	}
}

func TestParentBuy_FreeCourseEnrollsChildImmediately_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	course := f.course(f.teacher, "Khoá miễn phí", 0)

	order := f.mustBuy(course.ID)
	if order.Status != "completed" || !f.enrolled(course, f.child) || f.enrolled(course, f.parent) {
		t.Fatalf("đơn 0đ: status=%s con=%v phụ huynh=%v; muốn completed, chỉ con ghi danh", order.Status, f.enrolled(course, f.child), f.enrolled(course, f.parent))
	}
	if len(f.paymentNotices(f.child.ID)) != 1 || len(f.paymentNotices(f.parent.ID)) != 1 {
		t.Fatal("đơn 0đ cũng thông báo cho con và phụ huynh")
	}
}
