package service

// Báo khai giảng chỉ khi khoá THẬT SỰ mua được (có lớp mở còn chỗ, cùng quy tắc với open-classes), Postgres thật: bật lại lớp đầy
// không báo ai; tăng sĩ số tối đa hoặc gỡ học viên khỏi lớp đầy thì báo đúng một lần; thông báo nêu lớp còn chỗ.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// noticeClassID: class_id trong data của thông báo khai giảng.
func noticeClassID(t *testing.T, n model.Notification) string {
	t.Helper()
	var data map[string]string
	if err := json.Unmarshal(n.Data, &data); err != nil {
		t.Fatalf("data thông báo không đọc được: %v", err)
	}
	return data["class_id"]
}

func (f *cohortFixture) assertStillWaiting(courseID uuid.UUID, u model.User) {
	f.t.Helper()
	if row := f.subscription(courseID, u.ID); row == nil || row.NotifiedAt != nil {
		f.t.Errorf("%s phải vẫn đang chờ (notified_at rỗng): %+v", u.UserName, row)
	}
}

func TestIntake_ReactivatingFullClassNotifiesNobody_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	teacher, waiter := f.user("teacher"), f.user("waiter")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	full := f.class(course, "Lớp đầy", withMax(1), startsOn(5))
	f.seat(full, 1)
	f.subscribe(course.ID, waiter) // lớp đầy: khoá chưa mua được nên được đăng ký

	f.update(full.ID, dto.UpdateClassDTO{Status: strPtr("draft")})
	f.update(full.ID, dto.UpdateClassDTO{Status: strPtr("active")})
	if got := len(f.intakeNotices(waiter)); got != 0 {
		t.Fatalf("bật lại lớp đầy không được báo, có %d thông báo", got)
	}
	f.assertStillWaiting(course.ID, waiter)

	// Bật một lớp khác còn chỗ: báo, và thông báo nêu lớp còn chỗ (không phải lớp đầy dù lớp đầy khai giảng sớm hơn).
	other := f.class(course, "Lớp còn chỗ", withMax(10), startsOn(10), withStatus("draft"))
	f.update(other.ID, dto.UpdateClassDTO{Status: strPtr("active")})
	ns := f.intakeNotices(waiter)
	if len(ns) != 1 {
		t.Fatalf("có lớp còn chỗ phải báo 1 lần, có %d", len(ns))
	}
	if got := noticeClassID(t, ns[0]); got != other.ID.String() {
		t.Errorf("thông báo nêu class_id %s, muốn lớp còn chỗ %s", got, other.ID)
	}
	if ns[0].Content != "Lớp Lớp còn chỗ khai giảng "+other.StartDate.Format("02/01/2006")+". Vào trang khoá học để chọn lớp và đăng ký." {
		t.Errorf("content = %q", ns[0].Content)
	}
}

func TestIntake_RaisingCapacityNotifiesOnce_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher, waiter := f.user("teacher"), f.user("waiter")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	full := f.class(course, "Lớp K1", withMax(1))
	f.seat(full, 1)
	f.subscribe(course.ID, waiter)

	f.update(full.ID, dto.UpdateClassDTO{MaxStudents: maxStudentsPtr(30)})
	ns := f.intakeNotices(waiter)
	if len(ns) != 1 {
		t.Fatalf("tăng sĩ số 1→30 phải báo 1 lần, có %d", len(ns))
	}
	if got := noticeClassID(t, ns[0]); got != full.ID.String() {
		t.Errorf("class_id = %s, muốn %s", got, full.ID)
	}
	if row := f.subscription(course.ID, waiter.ID); row == nil || row.NotifiedAt == nil {
		t.Errorf("sau khi báo phải đặt notified_at: %+v", row)
	}

	// Gọi lại (sửa lớp lần nữa, hoặc gọi thẳng): không báo thêm ai.
	f.update(full.ID, dto.UpdateClassDTO{MaxStudents: maxStudentsPtr(31)})
	f.intake.NotifyIfCourseOpen(ctx, course.ID)
	if got := len(f.intakeNotices(waiter)); got != 1 {
		t.Errorf("lần gọi thứ hai không được báo lại, có %d", got)
	}
}

func TestIntake_RemovingStudentFromFullClassNotifiesOnce_Postgres(t *testing.T) {
	f := newCohortFixture(t)
	ctx := context.Background()
	teacher, waiter, seated := f.user("teacher"), f.user("waiter"), f.user("seated")
	course := f.cohortCourse(teacher, "Cohort", 499000)
	full := f.class(course, "Lớp K1", withMax(1))
	mustCreate(t, f.db, &model.StudentClass{StudentID: seated.ID, ClassID: full.ID, Status: "active"})
	f.subscribe(course.ID, waiter)

	if err := f.classes.RemoveStudentFromClass(ctx, full.ID, seated.ID, f.admin.ID, true); err != nil {
		t.Fatalf("RemoveStudentFromClass: %v", err)
	}
	ns := f.intakeNotices(waiter)
	if len(ns) != 1 {
		t.Fatalf("gỡ học viên khỏi lớp đầy phải báo 1 lần, có %d", len(ns))
	}
	if got := noticeClassID(t, ns[0]); got != full.ID.String() {
		t.Errorf("class_id = %s, muốn %s", got, full.ID)
	}

	f.intake.NotifyIfCourseOpen(ctx, course.ID)
	if got := len(f.intakeNotices(waiter)); got != 1 {
		t.Errorf("lần gọi thứ hai không được báo lại, có %d", got)
	}
}

func maxStudentsPtr(n int) *int { return &n }
