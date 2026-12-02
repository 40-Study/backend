package service

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// Luật "khoá tự học không có lớp": chỉ khoá theo lớp (delivery_mode = cohort) mới có lớp. Hai chỗ thực thi: tạo/chuyển lớp vào khoá
// (ClassService) và đổi khoá từ cohort sang self_paced khi còn lớp (CourseService). Dữ liệu cũ được chuyển bằng migration
// (database.runCohortForCoursesWithClasses).
// CourseNotCohortCode (course_intake_service.go) cũng là mã của lỗi tạo/chuyển lớp vào khoá tự học (422).
const (
	// CourseHasClassesCode: đổi khoá sang tự học khi khoá còn lớp chưa lưu trữ. 409.
	CourseHasClassesCode = "COURSE_HAS_CLASSES"
)

// ErrCourseNotCohort: 422 COURSE_NOT_COHORT.
var ErrCourseNotCohort = &apperr.KnownError{
	Status:  http.StatusUnprocessableEntity,
	Code:    CourseNotCohortCode,
	Message: "Khoá tự học không có lớp. Hãy đổi khoá sang hình thức học theo lớp trước khi tạo lớp.",
}

// ErrCourseHasClasses: 409 COURSE_HAS_CLASSES.
var ErrCourseHasClasses = apperr.ConflictCode(CourseHasClassesCode,
	"Khoá đang có lớp chưa lưu trữ nên không thể chuyển sang tự học. Hãy lưu trữ hoặc xoá các lớp trước.")

// errCourseNotFoundForClass: giữ nguyên thông điệp cũ của CreateClass/UpdateClass khi khoá không tồn tại.
var errCourseNotFoundForClass = errors.New("course not found")

// ensureCourseAcceptsClasses: khoá phải tồn tại và là khoá theo lớp. Khoá không tồn tại trả lỗi "course not found" như trước.
func ensureCourseAcceptsClasses(ctx context.Context, courses courseModeReader, courseID uuid.UUID) error {
	course, err := courses.GetByID(ctx, courseID)
	if err != nil {
		return err
	}
	if course == nil {
		return errCourseNotFoundForClass
	}
	if course.DeliveryMode != model.CourseDeliveryModeCohort {
		return ErrCourseNotCohort
	}
	return nil
}

type courseModeReader interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.Course, error)
}
