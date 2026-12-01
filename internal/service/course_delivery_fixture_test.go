package service

// Fixture chung cho test hình thức học (self_paced/cohort) + đăng ký báo khai giảng (Postgres thật, schema tạm).

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type cohortFixture struct {
	*csFixture
	intake  *CourseIntakeService
	classes *ClassService
	admin   model.User
}

func newCohortFixture(t *testing.T) *cohortFixture {
	t.Helper()
	f := newCSFixture(t)
	f.cart.WithCohortGate(f.sel)
	f.enroll.SetCohortGate(f.sel)
	intake := NewCourseIntakeService(repository.NewCourseIntakeRepository(f.db), f.sel)
	intake.SetNotifier(f.sel.notifier)
	classes := NewClassService(repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db),
		s4TeacherRepo{teachers: map[uuid.UUID]bool{}}, nil, nil).WithOpenNotifier(intake)
	return &cohortFixture{csFixture: f, intake: intake, classes: classes, admin: f.user("admin")}
}

// cohortCourse: khoá đã xuất bản, học theo lớp, có phí price (0 = miễn phí).
func (f *cohortFixture) cohortCourse(teacher model.User, title string, price int64) model.Course {
	f.t.Helper()
	c := f.course(teacher, title, price)
	if err := f.db.Model(&c).Update("delivery_mode", model.CourseDeliveryModeCohort).Error; err != nil {
		f.t.Fatal(err)
	}
	c.DeliveryMode = model.CourseDeliveryModeCohort
	return c
}

func (f *cohortFixture) courseDeliveryMode(courseID uuid.UUID) string {
	f.t.Helper()
	var mode string
	if err := f.db.Model(&model.Course{}).Select("delivery_mode").Where("id = ?", courseID).Scan(&mode).Error; err != nil {
		f.t.Fatal(err)
	}
	return mode
}

func (f *cohortFixture) subscription(courseID, userID uuid.UUID) *model.CourseIntakeSubscription {
	f.t.Helper()
	var rows []model.CourseIntakeSubscription
	if err := f.db.Where("course_id = ? AND user_id = ?", courseID, userID).Find(&rows).Error; err != nil {
		f.t.Fatal(err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

func (f *cohortFixture) subscribe(courseID uuid.UUID, u model.User) {
	f.t.Helper()
	if err := f.intake.Subscribe(context.Background(), courseID, u.ID); err != nil {
		f.t.Fatalf("Subscribe: %v", err)
	}
}

// intakeNotices: thông báo course_update của user có data.class_id (đúng loại thông báo khai giảng, không lẫn thông báo xếp lớp).
func (f *cohortFixture) intakeNotices(u model.User) []model.Notification {
	f.t.Helper()
	var out []model.Notification
	for _, n := range f.notices(u.ID) {
		if strings.HasPrefix(n.Title, "Khoá ") && strings.HasSuffix(n.Title, " đã mở lớp") {
			out = append(out, n)
		}
	}
	return out
}

func (f *cohortFixture) update(classID uuid.UUID, req dto.UpdateClassDTO) {
	f.t.Helper()
	if _, err := f.classes.UpdateClass(context.Background(), classID, f.admin.ID, true, req); err != nil {
		f.t.Fatalf("UpdateClass: %v", err)
	}
}
