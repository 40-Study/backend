package service

// Postgres thật: khoá tự học không có lớp, nên lựa chọn lớp còn sót (giỏ, mua lại, buy_now, thêm giỏ) bị BỎ QUA thay vì chặn
// thanh toán bằng CLASS_NOT_OPEN, và không bao giờ tạo thành viên lớp. Bỏ nhánh khoá tự học ở ResolveClassPick thì test ĐỎ.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// staleArchivedClass: lớp đã lưu trữ còn gắn vào khoá tự học (dữ liệu cũ trước luật mới), tạo thẳng bằng DB để khoá giữ nguyên self_paced.
func (f *csFixture) staleArchivedClass(course model.Course) model.Class {
	f.t.Helper()
	c := model.Class{Name: "Lớp cũ đã lưu trữ", CourseID: &course.ID, Status: "archived"}
	mustCreate(f.t, f.db, &c)
	return c
}

func (f *csFixture) classMemberships(student model.User) int64 {
	var n int64
	f.db.Model(&model.StudentClass{}).Where("student_id = ?", student.ID).Count(&n)
	return n
}

func TestOrder_SelfPacedCourse_StaleCartClassIgnored_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá tự học", 499000) // mặc định self_paced
	stale := f.staleArchivedClass(course)
	mustCreate(t, f.db, &model.CartItem{UserID: student.ID, CourseID: course.ID, ClassID: &stale.ID})

	// Giỏ không trả lớp của khoá tự học.
	cart, err := f.cart.GetCart(ctx, student.ID)
	if err != nil || len(cart.Items) != 1 || cart.Items[0].ClassID != nil || cart.Items[0].ClassName != nil {
		t.Fatalf("giỏ = %+v, %v; muốn class_id/class_name null cho khoá tự học", cart, err)
	}
	// Checkout giỏ: không CLASS_NOT_OPEN, đơn không có lớp; thanh toán không tạo thành viên lớp.
	order, err := f.orders.CreateOrder(ctx, student.ID, dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()})
	if err != nil || len(order.Items) != 1 || order.Items[0].ClassID != nil {
		t.Fatalf("checkout giỏ có lớp cũ của khoá tự học: %+v, %v; muốn tạo được đơn không có lớp", order, err)
	}
	f.pay(order.ID)
	if !f.enrolled(course, student) || f.classMemberships(student) != 0 {
		t.Errorf("enrolled=%v memberships=%d, muốn đã ghi danh và không vào lớp nào", f.enrolled(course, student), f.classMemberships(student))
	}
}

func TestOrder_SelfPacedCourse_BuyNowReorderAndExplicitPicksIgnored_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá tự học", 499000)
	stale := f.staleArchivedClass(course)

	// buy_now kèm class_selections trỏ lớp cũ (mua lại từ đơn cũ): đơn tạo được, không có lớp.
	order, err := f.buyNowWith(student, course.ID, dto.ClassSelectionDTO{CourseID: course.ID, ClassID: stale.ID})
	if err != nil || order.Items[0].ClassID != nil {
		t.Fatalf("buy_now với lớp cũ của khoá tự học: %+v, %v; muốn đơn không có lớp", order, err)
	}
	f.pay(order.ID)
	if f.classMemberships(student) != 0 {
		t.Errorf("memberships=%d, muốn 0", f.classMemberships(student))
	}

	// Thêm giỏ kèm class_id và đặt lớp cho mục giỏ: không lưu class_id cho khoá tự học.
	other := f.user("other")
	course2 := f.course(teacher, "Khoá tự học 2", 100000)
	stale2 := f.staleArchivedClass(course2)
	if item, err := f.cart.AddToCart(ctx, other.ID, dto.AddToCartDTO{CourseID: course2.ID, ClassID: &stale2.ID}); err != nil || item.ClassID != nil {
		t.Fatalf("AddToCart với lớp của khoá tự học: %+v, %v; muốn thêm được, không lưu lớp", item, err)
	}
	if item, err := f.cart.SetCartClass(ctx, other.ID, course2.ID, &stale2.ID); err != nil || item.ClassID != nil {
		t.Fatalf("SetCartClass với khoá tự học: %+v, %v; muốn bỏ chọn", item, err)
	}
	var stored model.CartItem
	f.db.Where("user_id = ? AND course_id = ?", other.ID, course2.ID).First(&stored)
	if stored.ClassID != nil {
		t.Errorf("cart_items.class_id = %v, muốn null", stored.ClassID)
	}
}

// Idempotency: giỏ còn class_id cũ của khoá tự học, retry cùng key sau khi đơn đã tạo không bị báo lệch payload.
func TestOrder_SelfPacedCourse_IdempotentReplayWithStaleCartClass_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, student := f.user("teacher"), f.user("student")
	course := f.course(teacher, "Khoá tự học", 499000)
	stale := f.staleArchivedClass(course)
	mustCreate(t, f.db, &model.CartItem{UserID: student.ID, CourseID: course.ID, ClassID: &stale.ID})
	orders := NewOrderService(repository.NewOrderRepository(f.db), repository.NewOrderItemRepository(f.db),
		repository.NewCourseRepository(f.db), repository.NewCartItemRepository(f.db), repository.NewIdempotencyKeyRepository(f.db), nil)
	orders.SetClassSelection(f.sel)
	req := dto.CreateOrderRequest{Source: "cart", IdempotencyKey: uuid.NewString()}
	first, err := orders.CreateOrder(ctx, student.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	// Giỏ được dọn sau khi tạo đơn; dựng lại mục giỏ cũ như lúc client retry trước khi giỏ kịp dọn.
	f.db.Where("user_id = ?", student.ID).Delete(&model.CartItem{})
	mustCreate(t, f.db, &model.CartItem{UserID: student.ID, CourseID: course.ID, ClassID: &stale.ID})
	again, err := orders.CreateOrder(ctx, student.ID, req)
	if err != nil || again.ID != first.ID {
		t.Fatalf("replay cùng key: %+v, %v; muốn trả lại đơn %s", again, err, first.ID)
	}
}
