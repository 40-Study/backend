package service

// Postgres thật: GET /enrollments mang course_delivery_mode của khoá (nhãn trên thẻ "Khoá học của tôi") và số câu truy vấn không
// tăng theo số ghi danh (Preload("Course") đã có sẵn cột delivery_mode, không gọi thêm mỗi khoá).

import (
	"context"
	"sync/atomic"
	"testing"

	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestGetMyEnrollments_CarriesCourseDeliveryModeWithoutExtraQueries(t *testing.T) {
	f := newS2Fixture(t)
	owner, student := f.user("owner"), f.user("student")
	cohort := markCohort(t, f.db, f.course(owner))
	selfPaced := f.course(owner)
	enrollInCourse(t, f.db, student.ID, cohort.ID)
	enrollInCourse(t, f.db, student.ID, selfPaced.ID)

	var queries atomic.Int64
	if err := f.db.Callback().Query().Before("gorm:query").Register("count_enrollment_queries", func(*gorm.DB) { queries.Add(1) }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.db.Callback().Query().Remove("count_enrollment_queries") })

	enrollRepo := repository.NewEnrollmentRepository(f.db)
	svc := NewEnrollmentService(enrollRepo, repository.NewCourseRepository(f.db), repository.NewLessonRepository(f.db), repository.NewVideoUploadRepository(f.db))

	queries.Store(0)
	res, err := svc.GetMyEnrollments(context.Background(), student.ID, "", 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	two := queries.Load()
	got := map[string]string{}
	for _, en := range res.Enrollments {
		got[en.CourseID.String()] = en.CourseDeliveryMode
	}
	if len(got) != 2 || got[cohort.ID.String()] != model.CourseDeliveryModeCohort || got[selfPaced.ID.String()] != model.CourseDeliveryModeSelfPaced {
		t.Fatalf("course_delivery_mode = %v, muốn cohort cho %s và self_paced cho %s", got, cohort.ID, selfPaced.ID)
	}

	// Thêm hai ghi danh nữa: số truy vấn giữ nguyên.
	enrollInCourse(t, f.db, student.ID, f.course(owner).ID)
	enrollInCourse(t, f.db, student.ID, markCohort(t, f.db, f.course(owner)).ID)
	queries.Store(0)
	res, err = svc.GetMyEnrollments(context.Background(), student.ID, "", 1, 20)
	if err != nil || len(res.Enrollments) != 4 {
		t.Fatalf("danh sách: %d ghi danh, err=%v", len(res.Enrollments), err)
	}
	if four := queries.Load(); four != two {
		t.Errorf("4 ghi danh dùng %d truy vấn, 2 ghi danh dùng %d: có N+1", four, two)
	}
}
