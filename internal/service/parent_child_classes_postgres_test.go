package service

// #11/#12: phụ huynh xem danh sách lớp và chi tiết một lớp của con. SQL THẬT trên schema tạm.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestParentChild_ListClasses_OnlyChildClassesWithTeacherAndSchedule(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()

	active := w.class("Lớp Python", "active", nil)
	w.class("Lớp đã xong", "completed", nil)
	w.class("Lớp đã rời", "dropped", nil)
	w.class("Lớp người khác", "", nil)
	for _, day := range []int{3, 1} { // thứ Tư, thứ Hai cùng giờ -> gộp, thứ Hai đứng trước
		w.must(w.db.Create(&model.ClassSchedule{ClassID: active.ID, DayOfWeek: day, StartTime: "19:00", EndTime: "20:30",
			IsActive: true, EffectiveFrom: ictDay(9, 1)}).Error)
	}

	got, err := w.svc.ListChildClasses(ctx, w.parent.ID, w.child.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if got.Total != 2 || len(got.Items) != 2 {
		t.Fatalf("muốn 2 lớp (active + completed), nhận total=%d %+v", got.Total, got.Items)
	}
	var py *struct{ name, summary, teacher, instructor string }
	for _, it := range got.Items {
		if it.ID == active.ID.String() {
			py = &struct{ name, summary, teacher, instructor string }{it.Name, it.ScheduleSummary, it.TeacherName, it.InstructorID}
		} else if it.ScheduleSummary != "" {
			t.Errorf("lớp không có lịch phải có schedule_summary rỗng, nhận %q", it.ScheduleSummary)
		}
	}
	if py == nil {
		t.Fatal("thiếu lớp đang học")
	}
	if py.summary != "T2, T4 · 19:00–20:30" {
		t.Errorf("schedule_summary = %q", py.summary)
	}
	if py.teacher != w.teacher.UserName || py.instructor != w.teacher.ID.String() {
		t.Errorf("giảng viên = %q/%q, muốn %q/%s", py.teacher, py.instructor, w.teacher.UserName, w.teacher.ID)
	}

	page2, err := w.svc.ListChildClasses(ctx, w.parent.ID, w.child.ID, 2, 1)
	if err != nil || page2.Total != 2 || len(page2.Items) != 1 {
		t.Fatalf("phân trang: %+v %v", page2, err)
	}
}

func TestParentChild_ClassesRequireLink(t *testing.T) {
	w := newParentChildWorld(t) // KHÔNG liên kết
	c := w.class("Lớp", "active", nil)
	ctx := context.Background()
	_, err := w.svc.ListChildClasses(ctx, w.parent.ID, w.child.ID, 1, 20)
	wantKnown(t, err, 403, childNotLinkedCode)
	_, err = w.svc.GetChildClass(ctx, w.parent.ID, w.child.ID, c.ID)
	wantKnown(t, err, 403, childNotLinkedCode)
}

func TestParentChild_ClassDetail(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()
	courseID := w.courseWithEnrollment(w.teacher, w.child).ID
	c := w.class("Lớp Go", "active", &courseID)
	a := w.assignment(c, "Bài 1", nil, true)

	w.session(c, 1, ictDay(11, 10), model.AttendancePresent)
	w.session(c, 2, ictDay(11, 12), model.AttendanceLate)
	w.session(c, 3, ictDay(11, 30), "")
	// Điểm danh của HỌC SINH KHÁC ở cùng buổi không được rò sang con.
	other := w.session(c, 4, ictDay(11, 14), "")
	w.must(w.db.Create(&model.SessionAttendance{SessionID: other.ID, StudentID: w.other.ID, Status: model.AttendanceAbsent}).Error)
	w.grade(c, &a, 8, 10, ictDay(11, 13))
	w.grade(c, nil, 7, 10, ictDay(11, 14))

	got, err := w.svc.GetChildClass(ctx, w.parent.ID, w.child.ID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CourseID == nil || *got.CourseID != courseID.String() || got.Teacher == nil || got.Teacher.InstructorID != w.teacher.ID.String() {
		t.Errorf("thông tin lớp sai: %+v teacher=%+v", got, got.Teacher)
	}
	if len(got.Sessions) != 4 || got.Sessions[0].Title != "Buổi 1" {
		t.Fatalf("muốn 4 buổi theo ngày, nhận %+v", got.Sessions)
	}
	if s := got.Sessions[0]; s.AttendanceStatus == nil || *s.AttendanceStatus != "present" || s.StartTime.Hour() != 19 {
		t.Errorf("buổi 1: %+v", s)
	}
	if s := got.Sessions[2]; s.AttendanceStatus != nil { // buổi 14/11 (thứ 3 theo ngày) — chỉ học sinh khác được điểm danh
		t.Errorf("buổi của học sinh khác không được hiện điểm danh cho con: %+v", s)
	}
	if len(got.Grades) != 2 || got.Grades[0].AssignmentID != nil || got.Grades[1].AssignmentID == nil {
		t.Errorf("điểm (mới chấm trước): %+v", got.Grades)
	}
	if at := got.Attendance; at.TotalSessions != 2 || at.Present != 1 || at.Late != 1 || at.Absent != 0 {
		t.Errorf("tổng hợp điểm danh: %+v", at)
	}

	// Lớp con không học / đã rời -> 404; id ngẫu nhiên -> 404.
	for name, id := range map[string]uuid.UUID{
		"lớp người khác": w.class("Khác", "", nil).ID,
		"lớp đã rời":     w.class("Rời", "dropped", nil).ID,
		"id ngẫu nhiên":  uuid.New(),
	} {
		_, err := w.svc.GetChildClass(ctx, w.parent.ID, w.child.ID, id)
		if err == nil {
			t.Errorf("%s: muốn 404, nhận nil", name)
			continue
		}
		wantKnown(t, err, 404, "ERR_NOT_FOUND")
	}
}

// Phụ huynh tắt quyền xem điểm/điểm danh: chi tiết lớp vẫn mở nhưng không có điểm và điểm danh.
func TestParentChild_ClassDetail_RespectsGradeAndAttendanceFlags(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(false, false)
	c := w.class("Lớp", "active", nil)
	w.session(c, 1, ictDay(11, 10), model.AttendanceAbsent)
	w.grade(c, nil, 2, 10, ictDay(11, 10))
	got, err := w.svc.GetChildClass(context.Background(), w.parent.ID, w.child.ID, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Grades) != 0 || got.Attendance.TotalSessions != 0 || got.Sessions[0].AttendanceStatus != nil {
		t.Errorf("lộ dữ liệu bị tắt quyền: grades=%+v attendance=%+v session=%+v", got.Grades, got.Attendance, got.Sessions[0])
	}
}
