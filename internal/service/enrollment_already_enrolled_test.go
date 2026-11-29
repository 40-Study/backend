package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// Discord #2: đăng ký lại khoá đang ghi danh (chưa xoá mềm) phải là 409 ALREADY_ENROLLED, không phải lỗi thường
// (handler cũ trả 400). Đổi lại errors.New ở enrollment_service.go -> test ĐỎ.
func TestEnroll_DaGhiDanh_TraConflictCoCode(t *testing.T) {
	courseID := uuid.New()
	existing := &model.Enrollment{CourseID: courseID, EnrolledAt: time.Now()}
	svc := NewEnrollmentService(&fakeEnrollmentRepoWatched{unscopedEnrollment: existing},
		&fakeCourseRepoWatched{}, &fakeLessonRepoWatched{}, nil)

	_, err := svc.Enroll(context.Background(), uuid.New(), courseID)
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("err = %v, muon *apperr.KnownError", err)
	}
	if known.Status != http.StatusConflict || known.Code != "ALREADY_ENROLLED" {
		t.Errorf("status/code = %d/%s, muon 409/ALREADY_ENROLLED", known.Status, known.Code)
	}
}
