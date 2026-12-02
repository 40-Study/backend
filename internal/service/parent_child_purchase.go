package service

// parent_child_purchase.go — phụ huynh mua khoá cho con (Discord: "Phụ huynh không mua được khoá học cho con").
// Đã chốt: phụ huynh chọn lớp cho con luôn; voucher tính theo con. Thanh toán đi tiếp bằng các route trả hộ sẵn có
// (/parent/children/:id/orders/:orderId/payment-intent, check-payment...) vì đơn thuộc về con.

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

const (
	// ClassRequiredCode: khoá theo lớp mà phụ huynh chưa chọn lớp (400, kèm course_id).
	ClassRequiredCode = "ERR_CLASS_REQUIRED"
	// ScheduleConflictCode: lớp chọn trùng giờ với lớp con đang học (409, kèm class_id và lớp trùng).
	ScheduleConflictCode = "ERR_SCHEDULE_CONFLICT"
)

type childOrderCreator interface {
	CreateOrderForChild(ctx context.Context, parentID, childID uuid.UUID, req dto.CreateOrderRequest) (*dto.OrderResponse, error)
}

type cohortChecker interface {
	TakesClasses(ctx context.Context, courseID uuid.UUID) (bool, error)
}

type scheduleClashFinder interface {
	FindClash(ctx context.Context, studentID, classID uuid.UUID) (*repository.ScheduleClash, error)
}

// SetPurchase bật mua cho con. Tách khỏi constructor để các test trả hộ sẵn có không phải dựng thêm phụ thuộc.
func (s *ParentTuitionService) SetPurchase(creator childOrderCreator, cohorts cohortChecker, clashes scheduleClashFinder) {
	s.creator, s.cohorts, s.clashes = creator, cohorts, clashes
}

// CreateChildOrder: kiểm liên kết + quyền thanh toán, mỗi khoá theo lớp phải có lớp và lớp không trùng giờ với lớp con
// đang học, rồi tạo đơn mua ngay cho con (người trả = phụ huynh). Con đã học khoá / đang có đơn mở cho khoá: 409.
func (s *ParentTuitionService) CreateChildOrder(ctx context.Context, parentID, childID uuid.UUID, idempotencyKey string, req dto.ParentChildOrderRequest) (*dto.ParentChildOrderDTO, error) {
	if err := s.requirePayer(ctx, parentID, childID); err != nil {
		return nil, err
	}
	if s.creator == nil || s.cohorts == nil || s.clashes == nil {
		return nil, fmt.Errorf("parent purchase is not configured")
	}

	picks := make(map[uuid.UUID]uuid.UUID, len(req.ClassSelections))
	for _, sel := range req.ClassSelections {
		picks[sel.CourseID] = sel.ClassID
	}
	seen := map[uuid.UUID]bool{}
	for _, raw := range req.CourseIDs {
		courseID, err := uuid.Parse(raw)
		if err != nil {
			return nil, apperr.BadRequestCode("ERR_VALIDATION", "Mã khoá học không hợp lệ.")
		}
		if seen[courseID] {
			continue
		}
		seen[courseID] = true
		cohort, err := s.cohorts.TakesClasses(ctx, courseID)
		if err != nil {
			return nil, err
		}
		if !cohort {
			continue
		}
		classID, ok := picks[courseID]
		if !ok {
			known := apperr.BadRequestCode(ClassRequiredCode, "Khoá học này học theo lớp. Hãy chọn lớp cho con.")
			known.Fields = map[string]any{"course_id": courseID}
			return nil, known
		}
		clash, err := s.clashes.FindClash(ctx, childID, classID)
		if err != nil {
			return nil, err
		}
		if clash != nil {
			return nil, scheduleConflictError(courseID, classID, clash)
		}
	}

	order, err := s.creator.CreateOrderForChild(ctx, parentID, childID, dto.CreateOrderRequest{
		Source: "buy_now", CourseIDs: req.CourseIDs, ClassSelections: req.ClassSelections,
		CouponCode: req.CouponCode, Note: req.Note, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	return &dto.ParentChildOrderDTO{OrderResponse: *order, PaymentState: orderPaymentState(order, s.now())}, nil
}

func scheduleConflictError(courseID, classID uuid.UUID, clash *repository.ScheduleClash) error {
	when := fmt.Sprintf("%s %s–%s", vnWeekday(clash.DayOfWeek), clash.StartTime, clash.EndTime)
	if clash.Date != "" {
		when = fmt.Sprintf("ngày %s, %s–%s", vnDate(clash.Date), clash.StartTime, clash.EndTime)
	}
	known := apperr.ConflictCode(ScheduleConflictCode,
		fmt.Sprintf("Lớp này trùng giờ với lớp %s con đang học (%s). Hãy chọn lớp khác.", clash.ClassName, when))
	known.Fields = map[string]any{
		"course_id": courseID, "class_id": classID,
		"conflict_class_id": clash.ClassID, "conflict_class_name": clash.ClassName,
	}
	return known
}
