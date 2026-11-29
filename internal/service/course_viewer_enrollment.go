package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// viewerEnrollment trả ghi danh còn hiệu lực của người xem với khoá, nil nếu là khách hoặc chưa ghi danh.
//
// "Còn hiệu lực" dùng ĐÚNG nguồn của luật khoá bài (gatherLessonLockInput): GetByUserAndCourse bỏ bản
// ghi đã huỷ (soft-delete). Không lọc expires_at vì đường học bài cũng không lọc; nếu lọc ở đây thì
// is_enrolled=false trong khi POST /enrollments vẫn báo "đã ghi danh" và bài vẫn mở, client tự mâu thuẫn.
func viewerEnrollment(ctx context.Context, enrollmentRepo repository.EnrollmentRepositoryInterface, viewerID, courseID uuid.UUID) (*model.Enrollment, error) {
	if viewerID == uuid.Nil {
		return nil, nil
	}
	return enrollmentRepo.GetByUserAndCourse(ctx, viewerID, courseID)
}

// applyViewerEnrollment điền is_enrolled/enrollment_id; enrollment nil giữ giá trị mặc định false/null.
func applyViewerEnrollment(detail *dto.CourseDetailDTO, enrollment *model.Enrollment) {
	if enrollment == nil {
		return
	}
	id := enrollment.ID
	detail.IsEnrolled = true
	detail.EnrollmentID = &id
}
