package service

// Hoàn tất đơn gỡ khoá đã mua khỏi giỏ người mua (Postgres thật): đơn trả phí (fulfillment trong transaction, như sau khi khớp
// giao dịch) và đơn 0đ mua ngay (buy_now, nơi tạo đơn không đụng giỏ). Khoá khác trong giỏ và giỏ người khác giữ nguyên.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (f *csFixture) inCart(u model.User, courseID uuid.UUID) bool {
	f.t.Helper()
	var n int64
	f.db.Model(&model.CartItem{}).Where("user_id = ? AND course_id = ?", u.ID, courseID).Count(&n)
	return n > 0
}

func TestFulfillment_RemovesPurchasedCoursesFromCart_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, buyer, other := f.user("teacher"), f.user("buyer"), f.user("other")
	bought, kept := f.course(teacher, "Khoá đã mua", 499000), f.course(teacher, "Khoá còn trong giỏ", 499000)
	for _, ci := range []model.CartItem{{UserID: buyer.ID, CourseID: bought.ID}, {UserID: buyer.ID, CourseID: kept.ID}, {UserID: other.ID, CourseID: bought.ID}} {
		mustCreate(t, f.db, &ci)
	}

	// Đơn trả phí: fulfillment chạy trong transaction của bước đối chiếu thanh toán.
	order := &model.Order{UserID: buyer.ID}
	err := f.db.Transaction(func(tx *gorm.DB) error {
		return completeOrderFulfillment(ctx, tx, repository.NewEnrollmentRepository(tx), repository.NewCourseRepository(tx), nil,
			[]model.OrderItem{{CourseID: bought.ID}}, order)
	})
	if err != nil {
		t.Fatalf("completeOrderFulfillment: %v", err)
	}
	if !f.enrolled(bought, buyer) {
		t.Fatal("fulfillment phải ghi danh")
	}
	if f.inCart(buyer, bought.ID) {
		t.Error("khoá đã mua phải rời giỏ người mua")
	}
	if !f.inCart(buyer, kept.ID) || !f.inCart(other, bought.ID) {
		t.Error("khoá khác trong giỏ và giỏ người khác phải giữ nguyên")
	}

	// Đơn 0đ mua ngay: tự hoàn tất lúc tạo đơn, khoá cũng rời giỏ.
	free := f.course(teacher, "Khoá miễn phí", 0)
	mustCreate(t, f.db, &model.CartItem{UserID: buyer.ID, CourseID: free.ID})
	if _, err := f.orders.CreateOrder(ctx, buyer.ID, dto.CreateOrderRequest{Source: "buy_now", CourseIDs: []string{free.ID.String()}}); err != nil {
		t.Fatalf("CreateOrder 0đ buy_now: %v", err)
	}
	if !f.enrolled(free, buyer) {
		t.Fatal("đơn 0đ phải ghi danh")
	}
	if f.inCart(buyer, free.ID) {
		t.Error("đơn 0đ mua ngay xong khoá phải rời giỏ")
	}
	if !f.inCart(buyer, kept.ID) {
		t.Error("mua ngay không được đụng khoá khác trong giỏ")
	}
}
