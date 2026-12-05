package service

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// resolveClassPicks gộp lựa chọn lớp của đơn: mục giỏ (cartPicks, chỉ source=cart) bị class_selections ghi đè; buy_now chỉ có
// class_selections. Mục thuộc khoá không có trong đơn bị bỏ qua. Mỗi lựa chọn phải qua ResolveClassPick (400 CLASS_NOT_OPEN /
// 409 CLASS_FULL). classSelection nil (tính năng tắt) thì trả map rỗng.
func (s *OrderService) resolveClassPicks(ctx context.Context, userID uuid.UUID, courseIDs []uuid.UUID, cartPicks map[uuid.UUID]uuid.UUID,
	selections []dto.ClassSelectionDTO) (map[uuid.UUID]*model.Class, error) {
	picks := map[uuid.UUID]*model.Class{}
	if s.classSelection == nil {
		return picks, nil
	}
	inOrder := make(map[uuid.UUID]bool, len(courseIDs))
	for _, id := range courseIDs {
		inOrder[id] = true
	}
	wanted := map[uuid.UUID]uuid.UUID{}
	for courseID, classID := range cartPicks {
		if inOrder[courseID] {
			wanted[courseID] = classID
		}
	}
	for _, sel := range selections {
		if inOrder[sel.CourseID] {
			wanted[sel.CourseID] = sel.ClassID
		}
	}
	for _, courseID := range courseIDs { // theo thứ tự đơn để lỗi trả về ổn định
		classID, ok := wanted[courseID]
		if !ok {
			continue
		}
		class, err := s.classSelection.ResolveClassPickFor(ctx, userID, courseID, classID)
		if err != nil {
			return nil, err
		}
		if class != nil { // nil = khoá tự học, bỏ qua lựa chọn lớp
			picks[courseID] = class
		}
	}
	return picks, nil
}

// reapplyClassPicks: đơn pending đang mở được tái sử dụng thì ghi lại lớp của lần đặt này lên mục tương ứng. Khoá lần này không
// chọn lớp thì giữ nguyên lớp cũ của mục (không âm thầm xoá lựa chọn đã có).
func (s *OrderService) reapplyClassPicks(tx *gorm.DB, orderID uuid.UUID, courseIDs []uuid.UUID, picks map[uuid.UUID]*model.Class) error {
	if s.classSelection == nil {
		return nil
	}
	for _, courseID := range courseIDs {
		class := picks[courseID]
		if class == nil {
			continue
		}
		if err := s.classSelection.repo.SetOrderItemClass(tx, orderID, courseID, &class.ID); err != nil {
			return err
		}
	}
	return nil
}

// replayClassConflict (L4): cùng idempotency key nhưng lớp hiện tại của request KHÁC lớp của đơn đã tạo -> ErrIdempotencyPayloadMismatch,
// không replay lặng lẽ đơn với lớp cũ. Lớp hiệu lực = mục giỏ (chỉ source=cart) bị class_selections ghi đè, giống resolveClassPicks.
// Chỉ so những khoá request còn nói rõ lớp: retry sau khi giỏ đã được dọn (mục giỏ không còn) KHÔNG có thông tin lớp nào để so,
// nên vẫn replay bình thường (đó chính là ca idempotency phục vụ). class_selections tường minh đã nằm trong request hash.
func (s *OrderService) replayClassConflict(ctx context.Context, userID uuid.UUID, req dto.CreateOrderRequest, replayed *dto.OrderResponse) error {
	if s.classSelection == nil {
		return nil
	}
	effective := map[uuid.UUID]uuid.UUID{}
	if req.Source == "cart" {
		cartItems, err := s.cartRepo.GetByUserID(ctx, userID)
		if err != nil {
			return err
		}
		for _, it := range cartItems {
			if it.ClassID != nil && it.Class != nil {
				effective[it.CourseID] = *it.ClassID
			}
		}
	}
	for _, sel := range req.ClassSelections {
		effective[sel.CourseID] = sel.ClassID
	}
	for _, it := range replayed.Items {
		want, ok := effective[it.CourseID]
		if !ok || (it.ClassID != nil && *it.ClassID == want) {
			continue
		}
		// Khoá tự học bỏ qua lựa chọn lớp (resolveClassPicks) nên đơn replay không có lớp là đúng, không phải lệch payload.
		cohort, err := s.classSelection.TakesClasses(ctx, it.CourseID)
		if err != nil {
			return err
		}
		if cohort {
			return ErrIdempotencyPayloadMismatch
		}
	}
	return nil
}
