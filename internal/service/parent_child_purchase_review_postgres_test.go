package service

// Phụ huynh mua cho con — các luật chốt sau review: người thanh toán trên biên lai là người cấp mã chuyển khoản, trùng lịch
// xét cả lớp trong cùng đơn và lớp ở đơn mở khác của con, con không huỷ/đổi giá đơn phụ huynh tạo (phụ huynh huỷ được),
// danh sách đơn admin có người đặt.

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestParentBuy_ReceiptPayerIsWhoIssuedThePaymentCode_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()

	// Phụ huynh A tạo đơn, chưa ai cấp mã: biên lai không khẳng định A là người trả.
	order := f.mustBuy(f.course(f.teacher, "Khoá biên lai", 300000).ID)
	if name := f.tuition.receiptPayerName(ctx, order.ID); name != "" {
		t.Fatalf("chưa ai cấp mã mà biên lai ghi người trả %q", name)
	}

	// Phụ huynh B (cũng liên kết, có quyền trả) cấp mã và trả: biên lai ghi B, không phải A.
	other := f.user("parent-b")
	f.link(other, f.child, model.ParentStudentStatusActive, true)
	if _, err := f.tuition.CreatePaymentIntent(ctx, other.ID, f.child.ID, order.ID, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	f.pay(order.ID)
	if name := f.tuition.receiptPayerName(ctx, order.ID); name != absenceUserName(other) {
		t.Fatalf("người thanh toán = %q, muốn phụ huynh B %q (người cấp mã)", name, absenceUserName(other))
	}
}

func TestParentBuy_EachPersonGetsOnePaymentNotice_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()
	order := f.mustBuy(f.course(f.teacher, "Khoá một thông báo", 300000).ID)

	// Phụ huynh B (người khác phụ huynh đặt đơn) cấp mã và trả: A, B và con mỗi người đúng một thông báo + một sự kiện socket.
	other := f.user("parent-b")
	f.link(other, f.child, model.ParentStudentStatusActive, true)
	if _, err := f.tuition.CreatePaymentIntent(ctx, other.ID, f.child.ID, order.ID, "qr_transfer"); err != nil {
		t.Fatal(err)
	}
	f.pay(order.ID)

	for who, u := range map[string]model.User{"con": f.child, "phụ huynh đặt đơn": f.parent, "phụ huynh trả": other} {
		if n := len(f.paymentNotices(u.ID)); n != 1 {
			t.Errorf("%s nhận %d thông báo payment_success, muốn 1", who, n)
		}
		if n := len(f.pusher.to(u.ID, order.ID)); n != 1 {
			t.Errorf("%s nhận %d sự kiện payment_status, muốn 1", who, n)
		}
	}
	if got := f.paymentNotices(f.child.ID); len(got) == 1 && got[0].Title != "Phụ huynh đã mua khoá học cho bạn" {
		t.Errorf("thông báo của con = %q", got[0].Title)
	}
	if got := f.paymentNotices(other.ID); len(got) == 1 {
		wantContent(t, got[0], f.child.UserName, "Khoá một thông báo")
	}
}

func TestParentBuy_ScheduleClashAcrossPicksAndOpenOrders_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()
	mon := func(class model.Class, from, to model.TimeOfDay) {
		mustCreate(t, f.db, &model.ClassSchedule{ClassID: class.ID, DayOfWeek: 1, StartTime: from, EndTime: to, EffectiveFrom: *dayVN(1)})
	}
	c1, c2, c3 := f.course(f.teacher, "Khoá 1", 100000), f.course(f.teacher, "Khoá 2", 100000), f.course(f.teacher, "Khoá 3", 100000)
	a, b, c := f.class(c1, "Lớp A"), f.class(c2, "Lớp B"), f.class(c3, "Lớp C")
	mon(a, "19:00", "21:00")
	mon(b, "20:00", "22:00")
	mon(c, "20:30", "21:30")

	// Hai lớp trùng giờ trong CÙNG một đơn.
	_, err := f.tuition.CreateChildOrder(ctx, f.parent.ID, f.child.ID, uuid.NewString(), dto.ParentChildOrderRequest{
		CourseIDs:       []string{c1.ID.String(), c2.ID.String()},
		ClassSelections: []dto.ClassSelectionDTO{pick(c1.ID, a.ID), pick(c2.ID, b.ID)},
	})
	wantKnown(t, err, 409, ScheduleConflictCode)

	// Đơn mở (chưa trả) đã giữ lớp A cho con: đơn mới chọn lớp C trùng giờ bị chặn.
	f.mustBuy(c1.ID, pick(c1.ID, a.ID))
	_, err = f.buy(f.parent, uuid.NewString(), c3.ID, pick(c3.ID, c.ID))
	wantKnown(t, err, 409, ScheduleConflictCode)
}

func TestParentBuy_ChildCannotCancelOrRepriceParentOrder_ParentCan_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	ctx := context.Background()
	course := f.course(f.teacher, "Khoá phụ huynh đặt", 300000)
	order := f.mustBuy(course.ID)

	if err := f.orders.CancelOrder(ctx, f.child.ID, order.ID, false, ""); !errors.Is(err, ErrParentCreatedOrder) {
		t.Fatalf("con huỷ đơn phụ huynh tạo: %v, muốn ErrParentCreatedOrder", err)
	}
	// Giá đổi (giảm giá khoá) rồi con bấm mua lại: không được ghi đè số tiền của đơn phụ huynh.
	if err := f.db.Model(&model.Course{}).Where("id = ?", course.ID).Update("price", 200000).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := f.orders.CreateOrder(ctx, f.child.ID, buyNow(course.ID)); !errors.Is(err, ErrOrderInProgress) || !errors.Is(err, ErrParentOrderPending) {
		t.Fatalf("con mua lại khi giá đổi: %v, muốn ErrParentOrderPending (vẫn là ErrOrderInProgress), không đổi giá đơn phụ huynh", err)
	}
	var saved model.Order
	f.db.First(&saved, "id = ?", order.ID)
	if saved.TotalAmount.IntPart() != 300000 || saved.Status != "pending" {
		t.Fatalf("đơn phụ huynh sau đó: %s %s, muốn giữ 300000 pending", saved.TotalAmount, saved.Status)
	}

	// Phụ huynh khác không huỷ được; đúng phụ huynh đặt thì huỷ được.
	other := f.user("parent-b")
	f.link(other, f.child, model.ParentStudentStatusActive, true)
	wantKnown(t, f.tuition.CancelChildOrder(ctx, other.ID, f.child.ID, order.ID, ""), 403, "ERR_NOT_ORDER_PURCHASER")
	wantKnown(t, f.tuition.CancelChildOrder(ctx, f.parent.ID, f.child.ID, uuid.New(), ""), 404, "")
	if err := f.tuition.CancelChildOrder(ctx, f.parent.ID, f.child.ID, order.ID, "mua nhầm"); err != nil {
		t.Fatalf("phụ huynh huỷ đơn mình đặt: %v", err)
	}
	f.db.First(&saved, "id = ?", order.ID)
	if saved.Status != "cancelled" {
		t.Fatalf("trạng thái = %s, muốn cancelled", saved.Status)
	}

	// Đơn con tự tạo: phụ huynh không huỷ thay con.
	own, err := f.buyNowWith(f.child, f.course(f.teacher, "Khoá con tự mua", 100000).ID)
	if err != nil {
		t.Fatal(err)
	}
	wantKnown(t, f.tuition.CancelChildOrder(ctx, f.parent.ID, f.child.ID, own.ID, ""), 403, "ERR_NOT_ORDER_PURCHASER")
}

func TestParentBuy_AdminListShowsPurchaser_Postgres(t *testing.T) {
	f := newParentBuyFx(t)
	bought := f.mustBuy(f.course(f.teacher, "Khoá admin xem", 100000).ID)
	own, err := f.buyNowWith(f.child, f.course(f.teacher, "Khoá con tự mua", 100000).ID)
	if err != nil {
		t.Fatal(err)
	}
	admin := NewAdminOrderService(repository.NewOrderRepository(f.db), repository.NewOrderItemRepository(f.db),
		repository.NewEnrollmentRepository(f.db), repository.NewCourseRepository(f.db))
	list, err := admin.ListOrders(context.Background(), repository.AdminOrderFilter{UserID: &f.child.ID, Page: 1, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, it := range list.Items {
		switch it.ID {
		case bought.ID:
			seen++
			if !it.PurchasedByParent || it.PurchaserID == nil || *it.PurchaserID != f.parent.ID || it.PurchaserEmail != f.parent.Email {
				t.Errorf("đơn phụ huynh mua: %+v, muốn người đặt = phụ huynh", it)
			}
		case own.ID:
			seen++
			if it.PurchasedByParent || it.PurchaserID != nil {
				t.Errorf("đơn con tự mua không có người đặt riêng: %+v", it)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("thấy %d/2 đơn trong danh sách admin", seen)
	}
}
