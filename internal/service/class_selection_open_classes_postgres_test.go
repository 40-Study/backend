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

func TestOpenClasses_FiltersSeatsMembershipAndSchedule_Postgres(t *testing.T) {
	f := newCSFixture(t)
	ctx := context.Background()
	teacher, viewer := f.user("teacher"), f.user("viewer")
	course := f.course(teacher, "Khoá chọn lớp", 499000)
	other := f.course(teacher, "Khoá khác", 499000)
	org := model.Organization{Name: "Trung tâm " + uuid.NewString()[:6]}
	mustCreate(t, f.db, &org)

	late := f.class(course, "B-đủ-chỗ", withMax(3), startsOn(5)) // 2 chỗ + viewer bên dưới = đủ 3
	f.seat(late, 2)
	first := f.class(course, "A-mở", startsOn(1), inOrg(&org))
	f.teach(first, teacher)
	lastDay := f.class(course, "C-hôm-nay-là-ngày-cuối", endsOn(0), startsOn(-10))
	f.class(course, "D-nháp", withStatus("draft"))
	f.class(course, "E-lưu-trữ", withStatus("archived"))
	f.class(course, "F-đã-kết-thúc", endsOn(-1), startsOn(-30))
	f.class(other, "G-khoá-khác")

	// Lịch của A: một lịch đang chạy vào thứ của (hôm nay + 2) và một lịch đã tắt. A chưa có buổi cụ thể nào.
	target := time.Now().In(vnZone).AddDate(0, 0, 2)
	active := model.ClassSchedule{ClassID: first.ID, DayOfWeek: int(target.Weekday()), StartTime: "19:00", EndTime: "21:00", EffectiveFrom: *dayVN(-7)}
	room := "P.301"
	active.Room = &room
	off := model.ClassSchedule{ClassID: first.ID, DayOfWeek: 1, StartTime: "08:00", EndTime: "09:00", EffectiveFrom: *dayVN(-7)}
	mustCreate(t, f.db, &active)
	mustCreate(t, f.db, &off)
	if err := f.db.Model(&off).Update("is_active", false).Error; err != nil { // default:true nuốt giá trị false lúc Create
		t.Fatal(err)
	}
	// B có buổi cụ thể ngày mai: next_session lấy từ buổi, không suy từ lịch.
	mustCreate(t, f.db, &model.ClassSession{ClassID: late.ID, SessionNumber: 1, Date: *dayVN(1), StartTime: "10:00", EndTime: "11:30"})
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: viewer.ID, ClassID: lastDay.ID, Role: "assistant"})
	mustCreate(t, f.db, &model.StudentClass{StudentID: viewer.ID, ClassID: late.ID, Status: "active"})

	guest, err := f.sel.OpenClasses(ctx, course.ID, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range guest {
		names = append(names, c.Name)
	}
	// Thứ tự start_date (rỗng cuối) rồi tên: C(-10), A(+1), B(+5); D/E/F/G bị loại.
	if want := []string{"C-hôm-nay-là-ngày-cuối", "A-mở", "B-đủ-chỗ"}; len(names) != 3 || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] {
		t.Fatalf("lớp trả về = %v, muốn %v", names, want)
	}
	c, a, b := guest[0], guest[1], guest[2]
	if b.MaxStudents == nil || *b.MaxStudents != 3 || b.StudentCount != 3 || b.SeatsLeft == nil || *b.SeatsLeft != 0 || !b.IsFull {
		t.Errorf("lớp đủ chỗ = %+v, muốn max=3 count=3 seats_left=0 is_full", b)
	}
	if a.SeatsLeft != nil || a.IsFull || a.MaxStudents != nil {
		t.Errorf("lớp không giới hạn = %+v, muốn seats_left=null is_full=false", a)
	}
	if a.OrganizationName == nil || *a.OrganizationName != org.Name || c.OrganizationName != nil {
		t.Errorf("organization_name: A=%v C=%v", a.OrganizationName, c.OrganizationName)
	}
	if len(a.Teachers) != 1 || a.Teachers[0].ID != teacher.ID || a.Teachers[0].FullName == "" {
		t.Errorf("giảng viên của A = %+v", a.Teachers)
	}
	if len(a.Schedules) != 1 || a.Schedules[0].StartTime != "19:00" || a.Schedules[0].EndTime != "21:00" || a.Schedules[0].Room == nil || *a.Schedules[0].Room != room {
		t.Errorf("lịch của A = %+v, muốn đúng 1 lịch đang hoạt động (lịch đã tắt bị loại)", a.Schedules)
	}
	if a.NextSession == nil || a.NextSession.Date != target.Format(dateLayout) || a.NextSession.StartTime != "19:00" {
		t.Errorf("next_session của A (suy từ lịch) = %+v, muốn %s 19:00", a.NextSession, target.Format(dateLayout))
	}
	if b.NextSession == nil || b.NextSession.Date != dayVN(1).Format(dateLayout) || b.NextSession.StartTime != "10:00" || b.NextSession.EndTime != "11:30" {
		t.Errorf("next_session của B (từ buổi cụ thể) = %+v", b.NextSession)
	}
	if guest[0].IsMember || guest[2].IsMember {
		t.Error("khách không được là thành viên lớp nào")
	}

	member, err := f.sel.OpenClasses(ctx, course.ID, viewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := map[string]bool{member[0].Name: member[0].IsMember, member[1].Name: member[1].IsMember, member[2].Name: member[2].IsMember}; !got["B-đủ-chỗ"] || got["A-mở"] || got["C-hôm-nay-là-ngày-cuối"] {
		t.Errorf("is_member = %v, muốn chỉ B (viewer là giảng viên của C, không phải học viên)", got)
	}
}

func TestOpenClasses_UnpublishedOrMissingCourseIs404_Postgres(t *testing.T) {
	f := newCSFixture(t)
	teacher := f.user("teacher")
	draft := f.course(teacher, "Nháp", 0)
	if err := f.db.Model(&draft).Update("status", model.CourseStatusDraft).Error; err != nil {
		t.Fatal(err)
	}
	for name, id := range map[string]uuid.UUID{"khoá nháp": draft.ID, "khoá không tồn tại": uuid.New()} {
		_, err := f.sel.OpenClasses(context.Background(), id, uuid.Nil)
		var known *apperr.KnownError
		if !errors.As(err, &known) || known.Status != http.StatusNotFound {
			t.Errorf("%s: err=%v, muốn 404", name, err)
		}
	}
}
