package service

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func pick(courseID, classID uuid.UUID) dto.ClassSelectionDTO {
	return dto.ClassSelectionDTO{CourseID: courseID, ClassID: classID}
}

func (f *csFixture) buyNowWith(student model.User, courseID uuid.UUID, picks ...dto.ClassSelectionDTO) (*dto.OrderResponse, error) {
	return f.orders.CreateOrder(context.Background(), student.ID, dto.CreateOrderRequest{
		Source: "buy_now", CourseIDs: []string{courseID.String()}, ClassSelections: picks, IdempotencyKey: uuid.NewString(),
	})
}

func (f *csFixture) orderCount(student model.User) int64 {
	var n int64
	f.db.Model(&model.Order{}).Where("user_id = ?", student.ID).Count(&n)
	return n
}

func TestOrder_ClassSelections_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course, other := f.course(teacher, "Khoá mua", 499000), f.course(teacher, "Khoá khác", 499000)
	c1, c2 := f.class(course, "Lớp 1"), f.class(course, "Lớp 2")
	full := f.class(course, "Đầy", withMax(1))
	f.seat(full, 1)

	t.Run("buy_now ghi lớp lên mục đơn và trả class_id/class_name", func(t *testing.T) {
		order, err := f.buyNowWith(student, course.ID, pick(course.ID, c1.ID))
		if err != nil || len(order.Items) != 1 || order.Items[0].ClassID == nil || *order.Items[0].ClassID != c1.ID || *order.Items[0].ClassName != "Lớp 1" {
			t.Fatalf("CreateOrder: %+v, %v", order, err)
		}
		got, err := f.orders.GetOrderByID(ctx, order.ID, student.ID, false)
		if err != nil || got.Items[0].ClassName == nil || *got.Items[0].ClassName != "Lớp 1" {
			t.Fatalf("GetOrderByID phải preload class: %+v, %v", got, err)
		}
		// Tạo lại đơn pending đang mở với lớp khác: đơn cũ được tái sử dụng và nhận lớp mới.
		again, err := f.buyNowWith(student, course.ID, pick(course.ID, c2.ID))
		if err != nil || again.ID != order.ID || *again.Items[0].ClassID != c2.ID {
			t.Fatalf("tái sử dụng đơn mở + đổi lớp: %+v, %v", again, err)
		}
	})

	t.Run("lớp đầy: 409 CLASS_FULL và không tạo đơn", func(t *testing.T) {
		buyer := f.user("buyer-full")
		_, err := f.buyNowWith(buyer, course.ID, pick(course.ID, full.ID))
		known := assertClassErr(t, err, http.StatusConflict, ClassFullCode, "lớp đầy")
		if known.Fields["course_id"] != course.ID || known.Fields["class_id"] != full.ID {
			t.Errorf("fields = %v", known.Fields)
		}
		if n := f.orderCount(buyer); n != 0 {
			t.Errorf("đã tạo %d đơn dù lớp đầy", n)
		}
	})

	t.Run("lớp thuộc khoá khác: 400 CLASS_NOT_OPEN", func(t *testing.T) {
		buyer := f.user("buyer-wrong")
		foreign := f.class(other, "Lớp khoá khác")
		_, err := f.buyNowWith(buyer, course.ID, pick(course.ID, foreign.ID))
		assertClassErr(t, err, http.StatusBadRequest, ClassNotOpenCode, "lớp khoá khác")
		if f.orderCount(buyer) != 0 {
			t.Error("không được tạo đơn")
		}
	})

	t.Run("lựa chọn cho khoá không có trong đơn bị bỏ qua", func(t *testing.T) {
		buyer := f.user("buyer-extra")
		order, err := f.buyNowWith(buyer, course.ID, pick(other.ID, uuid.New()))
		if err != nil || order.Items[0].ClassID != nil {
			t.Fatalf("muốn đơn tạo được không có lớp: %+v, %v", order, err)
		}
	})

	t.Run("source=cart dùng lớp của mục giỏ, class_selections ghi đè", func(t *testing.T) {
		for _, override := range []bool{false, true} {
			buyer := f.user("buyer-cart")
			if _, err := f.cart.AddToCart(ctx, buyer.ID, dto.AddToCartDTO{CourseID: course.ID, ClassID: &c1.ID}); err != nil {
				t.Fatal(err)
			}
			req := dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()}
			want := c1.ID
			if override {
				req.ClassSelections, want = []dto.ClassSelectionDTO{pick(course.ID, c2.ID)}, c2.ID
			}
			order, err := f.orders.CreateOrder(ctx, buyer.ID, req)
			if err != nil || order.Items[0].ClassID == nil || *order.Items[0].ClassID != want {
				t.Fatalf("override=%v: %+v, %v; muốn lớp %s", override, order, err, want)
			}
		}
	})
}

func TestOrder_ClassSelections_HashDiffersWhenPickDiffers(t *testing.T) {
	uid, course, a, b := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	base := dto.CreateOrderRequest{Source: "buy_now", CourseIDs: []string{course.String()}}
	withA, withB := base, base
	withA.ClassSelections, withB.ClassSelections = []dto.ClassSelectionDTO{pick(course, a)}, []dto.ClassSelectionDTO{pick(course, b)}
	if createOrderRequestHash(uid, withA) == createOrderRequestHash(uid, withB) || createOrderRequestHash(uid, base) == createOrderRequestHash(uid, withA) {
		t.Error("cùng idempotency key nhưng lớp khác phải bị coi là payload khác")
	}
	old := createOrderRequestHash(uid, base)
	base.ClassSelections = []dto.ClassSelectionDTO{}
	if createOrderRequestHash(uid, base) != old {
		t.Error("request không chọn lớp phải giữ nguyên hash cũ")
	}
}
