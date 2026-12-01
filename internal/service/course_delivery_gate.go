package service

// Chặn mua khoá học theo lớp (delivery_mode = cohort) khi chưa có lớp nào mở còn chỗ (contract
// plans/reports/course-delivery-mode-intake-contract-261201.md, Backend 2). "Lớp mở còn chỗ" dùng CÙNG quy tắc với
// GET /courses/:course_id/open-classes (ListActiveClasses + StudentCounts + seatsLeft), không có quy tắc thứ hai.

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// CourseNoOpenClassCode: khoá học theo lớp chưa có lớp mở còn chỗ nên chưa mua được (web chuyển sang "đăng ký nhận thông báo").
const CourseNoOpenClassCode = "COURSE_NO_OPEN_CLASS"

// ErrCourseNoOpenClass: 409 COURSE_NO_OPEN_CLASS.
func ErrCourseNoOpenClass(courseID uuid.UUID) *apperr.KnownError {
	return apperr.ConflictCode(CourseNoOpenClassCode,
		"Khoá học chưa mở lớp, hãy đăng ký nhận thông báo khai giảng").WithFields(map[string]any{"course_id": courseID})
}

// CohortPurchaseGate: kiểm khoá có mua/ghi danh được không theo hình thức học. Giỏ hàng, tạo đơn và ghi danh miễn phí gọi SAU khi
// đã kiểm lớp học viên chọn (CLASS_FULL/CLASS_NOT_OPEN thắng); khoá self_paced luôn qua.
type CohortPurchaseGate interface {
	EnsureCohortPurchasable(ctx context.Context, course *model.Course) error
}

// seatsLeft: số chỗ còn lại của lớp có giới hạn (không âm). Nguồn duy nhất của "đầy chỗ": open-classes, ResolveClassPick và chặn mua.
func seatsLeft(maxStudents, studentCount int) int {
	if left := maxStudents - studentCount; left > 0 {
		return left
	}
	return 0
}

// HasOpenClassWithSeat: khoá có ít nhất một lớp đang active, chưa kết thúc và còn chỗ (không giới hạn chỗ = còn chỗ).
func (s *ClassSelectionService) HasOpenClassWithSeat(ctx context.Context, courseID uuid.UUID) (bool, error) {
	class, err := s.FirstOpenClassWithSeat(ctx, courseID)
	return class != nil, err
}

// FirstOpenClassWithSeat: lớp mở còn chỗ đầu tiên của khoá theo thứ tự open-classes (khai giảng sớm nhất), nil khi không có.
func (s *ClassSelectionService) FirstOpenClassWithSeat(ctx context.Context, courseID uuid.UUID) (*model.Class, error) {
	classes, err := s.repo.ListActiveClasses(ctx, courseID, s.now().In(vnZone).Format(dateLayout))
	if err != nil || len(classes) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, len(classes))
	for i, c := range classes {
		ids[i] = c.ID
	}
	counts, err := s.repo.StudentCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range classes {
		if classes[i].MaxStudents == nil || seatsLeft(*classes[i].MaxStudents, counts[classes[i].ID]) > 0 {
			return &classes[i], nil
		}
	}
	return nil, nil
}

// EnsureCohortPurchasable: khoá cohort mà không có lớp mở còn chỗ → 409 COURSE_NO_OPEN_CLASS; mọi trường hợp khác nil.
func (s *ClassSelectionService) EnsureCohortPurchasable(ctx context.Context, course *model.Course) error {
	if course == nil || course.DeliveryMode != model.CourseDeliveryModeCohort {
		return nil
	}
	ok, err := s.HasOpenClassWithSeat(ctx, course.ID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrCourseNoOpenClass(course.ID)
	}
	return nil
}
