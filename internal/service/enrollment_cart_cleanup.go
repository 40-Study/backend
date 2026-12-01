package service

// Khoá đã ghi danh không còn nằm trong giỏ: sau ghi danh miễn phí (EnrollmentService.Enroll) và sau khi hoàn tất đơn
// (completeOrderFulfillment, cả đơn trả phí lẫn đơn 0đ, kể cả buy_now) khoá được gỡ khỏi giỏ của học viên. Dọn giỏ là việc phụ:
// lỗi chỉ được log, không bao giờ làm hỏng ghi danh hay giao dịch hoàn tất đơn.

import (
	"context"
	"log"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// SetCartRepo nối giỏ hàng để gỡ khoá khỏi giỏ sau khi ghi danh miễn phí (nil = không dọn giỏ).
func (s *EnrollmentService) SetCartRepo(r repository.CartItemRepositoryInterface) { s.cartRepo = r }

// removeEnrolledFromCart: gỡ khoá vừa ghi danh khỏi giỏ của học viên, lỗi chỉ log.
func (s *EnrollmentService) removeEnrolledFromCart(ctx context.Context, userID, courseID uuid.UUID) {
	if s.cartRepo == nil {
		return
	}
	if err := s.cartRepo.Delete(context.WithoutCancel(ctx), userID, courseID); err != nil {
		log.Printf("[ENROLL-CART] user=%s course=%s đã ghi danh nhưng gỡ khỏi giỏ lỗi: %v", userID, courseID, err)
	}
}

// removeFulfilledFromCartTx: gỡ các khoá của đơn vừa hoàn tất khỏi giỏ người mua, trong transaction của fulfillment nhưng sau một
// SAVEPOINT riêng: lỗi chỉ log và quay về savepoint, transaction hoàn tất đơn vẫn commit được.
func removeFulfilledFromCartTx(ctx context.Context, tx *gorm.DB, userID uuid.UUID, items []model.OrderItem) {
	if tx == nil || len(items) == 0 {
		return
	}
	courseIDs := make([]uuid.UUID, len(items))
	for i, item := range items {
		courseIDs[i] = item.CourseID
	}
	err := tx.WithContext(ctx).Transaction(func(sp *gorm.DB) error {
		return sp.Where("user_id = ? AND course_id IN ?", userID, courseIDs).Delete(&model.CartItem{}).Error
	})
	if err != nil {
		log.Printf("[ORDER-CART] user=%s đơn đã hoàn tất nhưng gỡ khoá khỏi giỏ lỗi: %v", userID, err)
	}
}
