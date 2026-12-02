package service

// Vá sau review PR #172 (M1, M2, L1, L2, L4, L5, L6): Postgres thật trên schema tạm. Mỗi test dựng đúng tình huống review mô tả
// rồi khẳng định kết quả quan sát được (vào lớp, thông báo, class_assigned_at), không chỉ "không lỗi".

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

// failingCartRepo: dọn giỏ luôn lỗi (mô phỏng ctx của request đã huỷ / DB lỗi sau khi đơn đã commit).
type failingCartRepo struct {
	repository.CartItemRepositoryInterface
}

func (failingCartRepo) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errors.New("cart clear failed")
}
func (failingCartRepo) DeleteByUserID(context.Context, uuid.UUID) error {
	return errors.New("cart clear failed")
}

func (f *csFixture) classAssignedAt(orderID uuid.UUID) *time.Time {
	f.t.Helper()
	var it model.OrderItem
	if err := f.db.Where("order_id = ?", orderID).First(&it).Error; err != nil {
		f.t.Fatal(err)
	}
	return it.ClassAssignedAt
}

// M1: đơn 0đ source=cart, dọn giỏ lỗi sau commit: lớp vẫn được xếp, học viên được báo, mục đánh dấu xong.
func TestOrder_FreeCartCheckout_CartClearFails_StillPlacesClass_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá 0đ giỏ", 0)
	class := f.class(course, "Lớp giỏ")
	if _, err := f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &class.ID}); err != nil {
		t.Fatal(err)
	}
	orders := NewOrderService(repository.NewOrderRepository(f.db), repository.NewOrderItemRepository(f.db),
		repository.NewCourseRepository(f.db), failingCartRepo{repository.NewCartItemRepository(f.db)}, nil, nil)
	orders.SetClassSelection(f.sel)

	_, err := orders.CreateOrder(ctx, student.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()})
	if err == nil {
		t.Fatal("dọn giỏ lỗi vẫn phải được báo cho caller (hành vi cũ giữ nguyên)")
	}
	if !f.enrolled(course, student) || !f.inClass(class, student) {
		t.Fatalf("enrolled=%v inClass=%v, muốn cả hai dù dọn giỏ lỗi", f.enrolled(course, student), f.inClass(class, student))
	}
	if ns := f.notices(student.ID); len(ns) != 1 {
		t.Errorf("học viên nhận %d thông báo, muốn 1", len(ns))
	}
	var order model.Order
	f.db.Where("user_id = ?", student.ID).First(&order)
	if f.classAssignedAt(order.ID) == nil {
		t.Error("class_assigned_at phải được ghi khi xếp lớp xong")
	}
}

// M2: tiến trình chết giữa commit và xếp lớp. Kiểm tra thanh toán / poll trạng thái / job đối soát đều chữa được, đúng một lần.
func TestRecover_CompletedOrderMissingClassStep_Postgres(t *testing.T) {
	f := newCSFixture(t)
	f.sel.recoverGrace = 0
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.course(teacher, "Khoá sống lại", 499000)
	class := f.class(course, "Lớp cứu")

	// paidWithoutClassStep: đơn hoàn tất + ghi danh nhưng bước xếp lớp không chạy (classSelection nil lúc commit).
	paidWithoutClassStep := func(name string) (model.User, uuid.UUID) {
		s := f.user(name)
		order, err := f.buyNowWith(s, course.ID, pick(course.ID, class.ID))
		if err != nil {
			t.Fatal(err)
		}
		f.payments.classSelection = nil
		f.pay(order.ID)
		f.payments.SetClassSelection(f.sel)
		if !f.enrolled(course, s) || f.inClass(class, s) || f.classAssignedAt(order.ID) != nil {
			t.Fatalf("%s: dựng tình huống sai (enrolled=%v inClass=%v)", name, f.enrolled(course, s), f.inClass(class, s))
		}
		return s, order.ID
	}

	t.Run("kiểm tra thanh toán trên đơn đã hoàn tất xếp lớp bù, chạy lại không gửi trùng", func(t *testing.T) {
		s, orderID := paidWithoutClassStep("check")
		f.sel.recoverGrace = time.Hour // lượt xếp lớp ngay sau commit có thể còn chạy: chưa được đụng
		if resp, err := f.payments.CheckAndProcessPayment(ctx, orderID, s.ID, false); err != nil || resp.Status != "completed" {
			t.Fatalf("CheckAndProcessPayment: %+v, %v", resp, err)
		}
		if f.inClass(class, s) {
			t.Fatal("đơn vừa hoàn tất (trong thời gian chừa) bị xếp lớp chồng với lượt đang chạy")
		}
		f.sel.recoverGrace = 0
		for i := 0; i < 3; i++ {
			if _, err := f.payments.CheckAndProcessPayment(ctx, orderID, s.ID, false); err != nil {
				t.Fatal(err)
			}
		}
		if !f.inClass(class, s) || f.classAssignedAt(orderID) == nil || len(f.notices(s.ID)) != 1 {
			t.Errorf("inClass=%v assignedAt=%v notices=%d, muốn vào lớp, đã đánh dấu, đúng 1 thông báo",
				f.inClass(class, s), f.classAssignedAt(orderID), len(f.notices(s.ID)))
		}
	})

	t.Run("poll payment-status trên đơn đã hoàn tất cũng chữa", func(t *testing.T) {
		s, orderID := paidWithoutClassStep("poll")
		if _, err := f.payments.GetPaymentStatus(ctx, orderID, s.ID, false); err != nil {
			t.Fatal(err)
		}
		if !f.inClass(class, s) || f.classAssignedAt(orderID) == nil {
			t.Errorf("inClass=%v assignedAt=%v", f.inClass(class, s), f.classAssignedAt(orderID))
		}
	})

	t.Run("job đối soát quét đơn hoàn tất còn dở, kể cả khi không có dịch vụ ngân hàng", func(t *testing.T) {
		s, orderID := paidWithoutClassStep("sweep")
		res, err := f.payments.ReconcileSweep(ctx, time.Now())
		if err != nil || res.ClassesRecovered < 1 {
			t.Fatalf("ReconcileSweep: %+v, %v, muốn ClassesRecovered >= 1", res, err)
		}
		if !f.inClass(class, s) || f.classAssignedAt(orderID) == nil || len(f.notices(s.ID)) != 1 {
			t.Errorf("inClass=%v assignedAt=%v notices=%d", f.inClass(class, s), f.classAssignedAt(orderID), len(f.notices(s.ID)))
		}
		if again, _ := f.payments.ReconcileSweep(ctx, time.Now()); again.ClassesRecovered != 0 {
			t.Errorf("lượt quét thứ hai vẫn chạy lại %d đơn, muốn 0 (đã đánh dấu)", again.ClassesRecovered)
		}
	})

	t.Run("lớp đầy thật sự là thất bại dứt khoát: báo xong, đánh dấu, không chạy lại mãi", func(t *testing.T) {
		tiny := f.class(course, "Lớp 1 chỗ", withMax(1))
		s := f.user("full")
		order, err := f.buyNowWith(s, course.ID, pick(course.ID, tiny.ID))
		if err != nil {
			t.Fatal(err)
		}
		f.payments.classSelection = nil
		f.pay(order.ID)
		f.payments.SetClassSelection(f.sel)
		f.seat(tiny, 1)
		f.sel.RecoverPending(ctx)
		f.sel.RecoverPending(ctx)
		if f.inClass(tiny, s) || f.classAssignedAt(order.ID) == nil || len(f.notices(s.ID)) != 1 {
			t.Errorf("inClass=%v assignedAt=%v notices=%d, muốn không vào lớp, đã đánh dấu, 1 thông báo",
				f.inClass(tiny, s), f.classAssignedAt(order.ID), len(f.notices(s.ID)))
		}
	})
}

// L1: dòng student_classes cũ (dropped) không được đọc thành "đã là thành viên" rồi im lặng: bật lại + báo.
func TestFulfillment_StaleDroppedRow_ReactivatedAndNotified_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá học lại", 499000)
	class := f.class(course, "Lớp cũ")
	mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "dropped"})
	order, err := f.buyNowWith(student, course.ID, pick(course.ID, class.ID))
	if err != nil {
		t.Fatal(err)
	}
	f.pay(order.ID)

	var rows []model.StudentClass
	f.db.Where("student_id = ? AND class_id = ?", student.ID, class.ID).Find(&rows)
	if len(rows) != 1 || rows[0].Status != "active" || !f.inClass(class, student) {
		t.Fatalf("dòng cũ = %+v, muốn đúng 1 dòng đã bật lại active", rows)
	}
	if ns := f.notices(student.ID); len(ns) != 1 {
		t.Fatalf("học viên nhận %d thông báo, muốn 1 (đã được xếp lớp)", len(ns))
	} else {
		wantContent(t, ns[0], "Bạn đã được xếp vào lớp Lớp cũ")
	}
}

// L2: giáo viên đã xếp học viên vào lớp B: lượt xếp lớp tự động không đưa vào lớp A thêm lần nữa.
func TestFulfillment_AlreadyInOtherClassOfCourse_NotPlacedTwice_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá hai lớp", 499000)
	a, b := f.class(course, "Lớp A"), f.class(course, "Lớp B")
	order, err := f.buyNowWith(student, course.ID, pick(course.ID, a.ID))
	if err != nil {
		t.Fatal(err)
	}
	mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: b.ID, Status: "active"}) // giáo viên xếp tay
	f.pay(order.ID)

	if f.inClass(a, student) || !f.inClass(b, student) {
		t.Fatalf("inA=%v inB=%v, muốn chỉ ở lớp B", f.inClass(a, student), f.inClass(b, student))
	}
	if len(f.notices(student.ID)) != 0 || len(f.notices(teacher.ID)) != 0 {
		t.Errorf("không có gì để báo: học viên=%d giảng viên=%d", len(f.notices(student.ID)), len(f.notices(teacher.ID)))
	}
	if f.classAssignedAt(order.ID) == nil {
		t.Error("bước xếp lớp đã xong, phải đánh dấu để không chạy lại")
	}
}

// L4: cùng idempotency key, lớp trong giỏ đã đổi: không replay lặng lẽ đơn với lớp cũ; retry sau khi giỏ đã dọn vẫn replay.
func TestOrder_Idempotency_CartPickChangeIsMismatch_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá idempotent", 499000)
	c1, c2 := f.class(course, "Lớp 1"), f.class(course, "Lớp 2")
	orders := NewOrderService(repository.NewOrderRepository(f.db), repository.NewOrderItemRepository(f.db),
		repository.NewCourseRepository(f.db), repository.NewCartItemRepository(f.db), repository.NewIdempotencyKeyRepository(f.db), nil)
	orders.SetClassSelection(f.sel)
	req := dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()}

	if _, err := f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &c1.ID}); err != nil {
		t.Fatal(err)
	}
	first, err := orders.CreateOrder(ctx, student.ID, req)
	if err != nil || *first.Items[0].ClassID != c1.ID {
		t.Fatalf("đơn đầu: %+v, %v", first, err)
	}
	if again, err := orders.CreateOrder(ctx, student.ID, req); err != nil || again.ID != first.ID {
		t.Fatalf("retry sau khi giỏ đã dọn phải replay đúng đơn đầu: %+v, %v", again, err)
	}
	if _, err := f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &c2.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := orders.CreateOrder(ctx, student.ID, req); !errors.Is(err, ErrIdempotencyPayloadMismatch) {
		t.Fatalf("giỏ đổi sang lớp khác cùng key: err=%v, muốn ErrIdempotencyPayloadMismatch", err)
	}
}

// L5: khoá chỉ còn lớp đã kết thúc: không có lớp nào để xếp, nên không báo "cần xếp lớp".
func TestFulfillment_NoPick_OnlyEndedClasses_NoInstructorNotice_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá hết lớp", 499000)
	ending := f.class(course, "Sắp kết thúc", startsOn(-30), endsOn(30)) // còn mở lúc đặt đơn (khoá theo lớp phải có lớp mở)
	order, err := f.buyNowWith(student, course.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&model.Class{}).Where("id = ?", ending.ID).Update("end_date", dayVN(-1)).Error; err != nil {
		t.Fatal(err)
	}
	f.pay(order.ID)
	if n := len(f.notices(teacher.ID)); n != 0 {
		t.Errorf("giảng viên nhận %d thông báo, muốn 0 (không có lớp nào còn mở)", n)
	}
}

// L6: lớp trong giỏ bị xoá mềm: giỏ trả class_id null và checkout không chặn bằng CLASS_NOT_OPEN.
func TestCart_SoftDeletedClassTreatedAsNoPick_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá lớp bị xoá", 499000)
	class := f.class(course, "Sẽ bị xoá")
	f.class(course, "Lớp còn mở") // khoá theo lớp phải còn lớp mở để mua không chọn lớp
	if _, err := f.cart.AddToCart(ctx, student.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &class.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.Delete(&class).Error; err != nil { // xoá mềm (BaseModel)
		t.Fatal(err)
	}

	cart, err := f.cart.GetCart(ctx, student.ID)
	if err != nil || len(cart.Items) != 1 || cart.Items[0].ClassID != nil || cart.Items[0].ClassName != nil {
		t.Fatalf("giỏ = %+v, %v; muốn class_id/class_name null", cart, err)
	}
	order, err := f.orders.CreateOrder(ctx, student.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()})
	if err != nil || order.Items[0].ClassID != nil {
		t.Fatalf("checkout với lớp đã xoá: %+v, %v; muốn tạo được đơn không có lớp", order, err)
	}
}
