package service

// Hình thức học = cohort: chặn mua/ghi danh khi chưa có lớp mở còn chỗ (Postgres thật). Phủ giỏ hàng, đơn (cart + buy_now) và
// ghi danh miễn phí; cohort có lớp mở thì qua; self_paced không bị ảnh hưởng; lớp học viên chọn mà đầy/đóng thì CLASS_FULL /
// CLASS_NOT_OPEN thắng COURSE_NO_OPEN_CLASS.

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestCohortGate_BlocksPurchaseWithoutOpenClass_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	paid := f.cohortCourse(teacher, "Cohort trả phí", 499000)
	free := f.cohortCourse(teacher, "Cohort miễn phí", 0)
	// Chỉ có lớp không "mở còn chỗ": nháp, lưu trữ, đã kết thúc, đủ chỗ.
	for _, c := range []model.Course{paid, free} {
		f.class(c, "nháp", withStatus("draft"))
		f.class(c, "lưu trữ", withStatus("archived"))
		f.class(c, "đã qua", endsOn(-1), startsOn(-30))
		full := f.class(c, "đầy", withMax(1))
		f.seat(full, 1)
	}

	t.Run("giỏ hàng: 409 COURSE_NO_OPEN_CLASS, không vào giỏ", func(t *testing.T) {
		buyer := f.user("cart")
		_, err := f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: paid.ID})
		known := assertClassErr(t, err, http.StatusConflict, CourseNoOpenClassCode, "giỏ hàng")
		if known.Message != "Khoá học chưa mở lớp, hãy đăng ký nhận thông báo khai giảng" || known.Fields["course_id"] != paid.ID {
			t.Errorf("message/fields = %q %v", known.Message, known.Fields)
		}
		if in, _ := f.cart.CheckCourseInCart(ctx, buyer.ID, paid.ID); in {
			t.Error("khoá bị chặn không được nằm trong giỏ")
		}
	})

	t.Run("đơn buy_now: 409 và không tạo đơn", func(t *testing.T) {
		buyer := f.user("buynow")
		_, err := f.buyNowWith(buyer, paid.ID)
		assertClassErr(t, err, http.StatusConflict, CourseNoOpenClassCode, "buy_now")
		if f.orderCount(buyer) != 0 {
			t.Error("không được tạo đơn")
		}
	})

	t.Run("đơn source=cart (khoá vào giỏ trước khi hết lớp): 409", func(t *testing.T) {
		buyer := f.user("ordercart")
		// Khoá vào giỏ khi còn lớp mở, sau đó lớp đóng lại.
		open := f.class(paid, "mở tạm")
		if _, err := f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: paid.ID}); err != nil {
			t.Fatalf("có lớp mở thì phải vào giỏ được: %v", err)
		}
		if err := f.db.Model(&open).Update("status", "archived").Error; err != nil {
			t.Fatal(err)
		}
		_, err := f.orders.CreateOrder(ctx, buyer.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()})
		assertClassErr(t, err, http.StatusConflict, CourseNoOpenClassCode, "source=cart")
		if f.orderCount(buyer) != 0 {
			t.Error("không được tạo đơn")
		}
	})

	t.Run("ghi danh miễn phí: 409 và chưa ghi danh", func(t *testing.T) {
		student := f.user("enroll")
		_, err := f.enroll.Enroll(ctx, student.ID, free.ID)
		assertClassErr(t, err, http.StatusConflict, CourseNoOpenClassCode, "free enroll")
		if f.enrolled(free, student) {
			t.Error("không được ghi danh")
		}
	})
}

func TestCohortGate_AllowsWhenOpenClassWithSeat_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	paid := f.cohortCourse(teacher, "Cohort trả phí", 499000)
	free := f.cohortCourse(teacher, "Cohort miễn phí", 0)
	f.class(paid, "mở không giới hạn")
	roomy := f.class(free, "còn 1 chỗ", withMax(2))
	f.seat(roomy, 1)

	buyer := f.user("buyer")
	if _, err := f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: paid.ID}); err != nil {
		t.Errorf("giỏ hàng: %v", err)
	}
	if _, err := f.buyNowWith(f.user("buyer2"), paid.ID); err != nil {
		t.Errorf("buy_now: %v", err)
	}
	if _, err := f.orders.CreateOrder(ctx, buyer.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()}); err != nil {
		t.Errorf("source=cart: %v", err)
	}
	student := f.user("enroll")
	if _, err := f.enroll.Enroll(ctx, student.ID, free.ID); err != nil || !f.enrolled(free, student) {
		t.Errorf("ghi danh miễn phí: %v", err)
	}
	// Có lớp chọn hợp lệ cũng qua.
	picker := f.user("picker")
	if _, err := f.buyNowWith(picker, paid.ID, pick(paid.ID, f.class(paid, "lớp được chọn").ID)); err != nil {
		t.Errorf("buy_now có chọn lớp: %v", err)
	}
}

func TestCohortGate_SelfPacedUnaffected_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	paid, free := f.course(teacher, "Tự học trả phí", 499000), f.course(teacher, "Tự học miễn phí", 0)
	if got := f.courseDeliveryMode(paid.ID); got != "self_paced" {
		t.Fatalf("delivery_mode mặc định = %q, muốn self_paced", got)
	}
	buyer := f.user("buyer")
	if _, err := f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: paid.ID}); err != nil {
		t.Errorf("giỏ hàng self_paced không có lớp: %v", err)
	}
	if _, err := f.buyNowWith(f.user("buyer2"), paid.ID); err != nil {
		t.Errorf("buy_now self_paced không có lớp: %v", err)
	}
	student := f.user("enroll")
	if _, err := f.enroll.Enroll(ctx, student.ID, free.ID); err != nil {
		t.Errorf("ghi danh self_paced không có lớp: %v", err)
	}
}

func TestCohortGate_PickedClassErrorsWin_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher := f.user("teacher")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	full := f.class(course, "đầy", withMax(1))
	f.seat(full, 1)
	draft := f.class(course, "nháp", withStatus("draft"))
	buyer := f.user("buyer")

	// Khoá chỉ có lớp đầy/nháp (không có lớp mở còn chỗ) nhưng học viên chọn lớp đó: lỗi LỚP thắng lỗi khoá.
	_, err := f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &full.ID})
	assertClassErr(t, err, http.StatusConflict, ClassFullCode, "giỏ + lớp đầy")
	_, err = f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &draft.ID})
	assertClassErr(t, err, http.StatusBadRequest, ClassNotOpenCode, "giỏ + lớp nháp")
	_, err = f.buyNowWith(buyer, course.ID, pick(course.ID, full.ID))
	assertClassErr(t, err, http.StatusConflict, ClassFullCode, "buy_now + lớp đầy")
	_, err = f.buyNowWith(buyer, course.ID, pick(course.ID, draft.ID))
	assertClassErr(t, err, http.StatusBadRequest, ClassNotOpenCode, "buy_now + lớp nháp")
}
