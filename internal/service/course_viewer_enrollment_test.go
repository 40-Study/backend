package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// viewerEnrollmentRepoStub: GetByUserAndCourse trả bản ghi chỉ cho đúng (user, course) đã ghi danh,
// giống repo thật (bản ghi soft-delete đã bị GORM loại trước khi tới đây).
type viewerEnrollmentRepoStub struct {
	repository.EnrollmentRepositoryInterface
	enrollment *model.Enrollment
	calls      int
}

func (s *viewerEnrollmentRepoStub) GetByUserAndCourse(_ context.Context, userID, courseID uuid.UUID) (*model.Enrollment, error) {
	s.calls++
	if s.enrollment != nil && s.enrollment.UserID == userID && s.enrollment.CourseID == courseID {
		return s.enrollment, nil
	}
	return nil, nil
}

func TestGetCourseBySlug_IsEnrolled(t *testing.T) {
	courseID, studentID, otherID := uuid.New(), uuid.New(), uuid.New()
	enrollment := &model.Enrollment{UserID: studentID, CourseID: courseID}
	enrollment.ID = uuid.New()

	cases := []struct {
		name     string
		viewer   uuid.UUID
		wantIn   bool
		wantID   *uuid.UUID
		wantCall int
	}{
		{"khach", uuid.Nil, false, nil, 0},
		{"dang nhap chua ghi danh", otherID, false, nil, 1},
		{"da ghi danh", studentID, true, &enrollment.ID, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &viewerEnrollmentRepoStub{enrollment: enrollment}
			course := &model.Course{Status: model.CourseStatusPublished}
			course.ID = courseID
			svc := NewCourseService(&publicCourseRepoStub{course: course}, nil, nil, repo)

			got, err := svc.GetCourseBySlug(context.Background(), "slug", tc.viewer, false)
			if err != nil {
				t.Fatalf("loi: %v", err)
			}
			if got.IsEnrolled != tc.wantIn {
				t.Errorf("is_enrolled = %v, muon %v", got.IsEnrolled, tc.wantIn)
			}
			if (got.EnrollmentID == nil) != (tc.wantID == nil) || (got.EnrollmentID != nil && *got.EnrollmentID != *tc.wantID) {
				t.Errorf("enrollment_id = %v, muon %v", got.EnrollmentID, tc.wantID)
			}
			if repo.calls != tc.wantCall {
				t.Errorf("so lan tra enrollment = %d, muon %d (khach khong cham DB)", repo.calls, tc.wantCall)
			}
		})
	}
}

type detailByIDCourseRepoStub struct {
	repository.CourseRepositoryInterface
	course *model.Course
}

func (s *detailByIDCourseRepoStub) GetDetailByID(context.Context, uuid.UUID) (*model.Course, error) {
	return s.course, nil
}

// GET /courses/:id lấy enrollment_id từ gatherLessonLockInput (không tra lần hai).
func TestGetCourseByID_TraEnrollmentID(t *testing.T) {
	course := &model.Course{Status: model.CourseStatusPublished}
	course.ID = uuid.New()
	enrollment := &model.Enrollment{}
	enrollment.ID = uuid.New()
	repo := &fakeEnrollmentRepoForLock{courseID: course.ID, enrollment: enrollment}
	got, err := NewCourseService(&detailByIDCourseRepoStub{course: course}, nil, nil, repo).GetCourseByID(context.Background(), course.ID, uuid.New(), false)
	if err != nil {
		t.Fatalf("loi: %v", err)
	}
	if !got.IsEnrolled || got.EnrollmentID == nil || *got.EnrollmentID != enrollment.ID {
		t.Fatalf("is_enrolled=%v enrollment_id=%v, muon true/%v", got.IsEnrolled, got.EnrollmentID, enrollment.ID)
	}
	repo.enrollment = nil
	got, _ = NewCourseService(&detailByIDCourseRepoStub{course: course}, nil, nil, repo).GetCourseByID(context.Background(), course.ID, uuid.New(), false)
	if got.IsEnrolled || got.EnrollmentID != nil {
		t.Fatalf("chua ghi danh: is_enrolled=%v enrollment_id=%v", got.IsEnrolled, got.EnrollmentID)
	}
}

// Contract mobile: khách phải thấy CẢ HAI khoá với giá trị false/null, không bị omitempty bỏ mất.
func TestCourseDetail_GuestJSONHasEnrollmentKeys(t *testing.T) {
	svc := NewCourseService(&publicCourseRepoStub{course: &model.Course{Status: model.CourseStatusPublished}}, nil, nil, nil)
	got, err := svc.GetCourseBySlug(context.Background(), "slug", uuid.Nil, false)
	if err != nil {
		t.Fatalf("loi: %v", err)
	}
	raw, _ := json.Marshal(got)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if v, ok := m["is_enrolled"]; !ok || v != false {
		t.Errorf("is_enrolled = %v (co khoa: %v), muon false", v, ok)
	}
	if v, ok := m["enrollment_id"]; !ok || v != nil {
		t.Errorf("enrollment_id = %v (co khoa: %v), muon null", v, ok)
	}
}
