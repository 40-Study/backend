package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// aiRowByClass tìm dòng của một lớp trong danh sách kết quả tool.
func aiRowByClass(rows []map[string]interface{}, classID uuid.UUID) map[string]interface{} {
	for _, row := range rows {
		if row["class_id"] == classID || row["class_id"] == classID.String() {
			return row
		}
	}
	return nil
}

// cohortEnrolled: khoá học theo lớp mà con đã ghi danh (điều kiện để lớp gắn khoá hiện trong lịch của học viên).
func (w *aiToolWorld) cohortEnrolled(courses ...model.Course) {
	w.t.Helper()
	for _, c := range courses {
		w.must(w.db.Model(&model.Course{}).Where("id = ?", c.ID).Update("delivery_mode", "cohort").Error)
		w.enroll(w.child, c)
	}
}

// Phụ huynh hỏi "giáo viên lớp X của con": tổng quan và lịch của con phải kèm khoá và ĐÚNG giảng viên chính của từng lớp.
func TestAITools_ChildOverviewAndSchedule_CarryCourseAndTeacherPerClass(t *testing.T) {
	w := newAIToolWorld(t)
	w.tools.now = time.Now // GetChildSchedule tính "sắp tới" theo giờ thật
	w.link(true, true)
	react := w.course(w.teacher, "ReactJS từ đầu", model.CourseStatusPublished, 300000)
	reactClass := w.class("Lớp ReactJS tối", "active", &react.ID)
	otherTeacher := w.user("t2", "TEACHER")
	python := w.course(otherTeacher, "Python cơ bản", model.CourseStatusPublished, 300000)
	w.cohortEnrolled(react, python)
	pythonClass := model.Class{Name: "Lớp Python sáng", Status: "active", CourseID: &python.ID}
	w.must(w.db.Create(&pythonClass).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: otherTeacher.ID, ClassID: pythonClass.ID, Role: "primary"}).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: w.teacher.ID, ClassID: pythonClass.ID, Role: "assistant"}).Error)
	w.must(w.db.Create(&model.StudentClass{StudentID: w.child.ID, ClassID: pythonClass.ID, Status: "active"}).Error)
	dropped := w.class("Lớp đã nghỉ", "dropped", nil)
	tomorrow := time.Now().In(sessionDayZone).AddDate(0, 0, 1)
	for _, c := range []model.Class{reactClass, pythonClass} {
		w.must(w.db.Create(&model.ClassSession{ClassID: c.ID, SessionNumber: 1, Date: tomorrow, StartTime: "19:00", EndTime: "20:30",
			Status: model.SessionScheduled}).Error)
	}
	args := map[string]interface{}{"child_id": w.child.ID.String(), "days_ahead": 7}

	check := func(source string, rows []map[string]interface{}) {
		t.Helper()
		reactRow, pythonRow := aiRowByClass(rows, reactClass.ID), aiRowByClass(rows, pythonClass.ID)
		if reactRow == nil || reactRow["teacher_id"] != w.teacher.ID || reactRow["course_title"] != react.Title || reactRow["teacher_name"] == nil {
			t.Fatalf("%s: lớp ReactJS phải kèm khoá và giảng viên chính của nó, nhận %s", source, aiToolJSON(rows))
		}
		if pythonRow == nil || pythonRow["teacher_id"] != otherTeacher.ID || pythonRow["course_title"] != python.Title {
			t.Fatalf("%s: lớp Python phải kèm giảng viên chính (không phải trợ giảng), nhận %s", source, aiToolJSON(rows))
		}
	}
	overview := w.wantOK(w.call("PARENT", w.parent, "get_child_overview", args))
	classes := overview["classes"].([]map[string]interface{})
	check("tổng quan", classes)
	if len(classes) != 2 || aiRowByClass(classes, dropped.ID) != nil {
		t.Fatalf("tổng quan chỉ liệt kê lớp con đang học, nhận %s", aiToolJSON(classes))
	}
	schedule := w.wantOK(w.call("PARENT", w.parent, "get_child_schedule", args))
	upcoming := schedule["upcoming_sessions"].([]map[string]interface{})
	check("lịch sắp tới", upcoming)
	if want := aiWeekdayVN(int(tomorrow.Weekday())); upcoming[0]["weekday"] != want || schedule["today_weekday"] == "" {
		t.Fatalf("buổi sắp tới phải kèm thứ tiếng Việt %q, nhận %s", want, aiToolJSON(upcoming[0]))
	}
	w.wantNoLeak(overview, "40study.test")
	w.wantNoLeak(schedule, "40study.test")

	// Phụ huynh chưa liên kết vẫn không lấy được gì.
	w.wantCode(w.call("PARENT", w.user("p2", "PARENT"), "get_child_overview", args), AIToolNotLinked)
}

// Buổi học gần đây của con có cả các buổi lớp đã diễn ra; trạng thái có mặt/vắng chỉ kèm khi có can_view_attendance.
func TestAITools_ChildRecentLearning_IncludesClassSessions(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(false, false)
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))
	course := w.course(w.teacher, "ReactJS từ đầu", model.CourseStatusPublished, 300000)
	class := w.class("Lớp ReactJS tối", "active", &course.ID)
	w.cohortEnrolled(course)
	w.session(class, 1, ictDay(11, 24), model.AttendanceAbsent)
	w.session(class, 2, ictDay(10, 1), model.AttendancePresent) // ngoài 7 ngày gần nhất
	args := map[string]interface{}{"child_id": w.child.ID.String()}

	out := w.wantOK(w.call("PARENT", w.parent, "get_child_recent_learning", args))
	rows := out["class_sessions"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["date"] != "2026-11-24" || rows[0]["weekday"] != "Thứ Ba" || rows[0]["teacher_id"] != w.teacher.ID || rows[0]["course_title"] != course.Title {
		t.Fatalf("phải có đúng buổi lớp trong 7 ngày kèm khoá và giảng viên, nhận %s", aiToolJSON(out))
	}
	note, _ := out["ghi_chu"].(string)
	if rows[0]["attended"] != "unknown" || rows[0]["session_status"] != "completed" || out["attendance_hidden"] != true ||
		!strings.Contains(note, "chưa được con cấp quyền xem chuyên cần") || strings.Contains(note, "hidden") || strings.Contains(note, "_") {
		t.Fatalf("thiếu can_view_attendance: không nêu có mặt/vắng, có ghi chú tiếng Việt không chứa tên trường, nhận %s", aiToolJSON(out))
	}
	w.wantNoLeak(out, "absent", "Vắng")

	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_attendance", true).Error)
	out = w.wantOK(w.call("PARENT", w.parent, "get_child_recent_learning", args))
	rows = out["class_sessions"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["attended"] != "no" || rows[0]["attendance_label"] != "Vắng" || out["attendance_hidden"] != nil {
		t.Fatalf("có can_view_attendance phải thấy con vắng buổi đó, nhận %s", aiToolJSON(out))
	}

	// Thiếu can_view_progress: cả tool bị từ chối, không có buổi lớp nào lọt ra.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_progress", false).Error)
	denied := w.call("PARENT", w.parent, "get_child_recent_learning", args)
	w.wantCode(denied, AIToolPermissionDenied)
}

// Lịch của tôi có cả buổi học trực tuyến mà trang lịch hiện ("Live: ..."), chỉ của lớp người gọi thuộc về.
func TestAITools_MySchedule_IncludesLiveSessionsOfOwnClasses(t *testing.T) {
	w := newAIToolWorld(t)
	course := w.course(w.teacher, "ReactJS từ đầu", model.CourseStatusPublished, 300000)
	class := w.class("Lớp ReactJS tối", "active", &course.ID)
	w.cohortEnrolled(course)
	at := func(days int) *time.Time { v := parentChildNow.AddDate(0, 0, days); return &v }
	live := func(title string, when *time.Time, status model.LivestreamSessionStatus) model.LivestreamSession {
		s := model.LivestreamSession{Title: title, HostID: w.teacher.ID, ClassID: class.ID, RoomName: "room-" + uuid.NewString()[:12],
			ScheduledAt: when, Status: status}
		w.must(w.db.Create(&s).Error)
		return s
	}
	inWindow := live("Buổi 23", at(2), model.LivestreamStatusScheduled)
	live("Buổi đã huỷ", at(3), model.LivestreamStatusCancelled)
	live("Buổi tháng sau", at(40), model.LivestreamStatusScheduled)

	titles := func(role string, user model.User) []string {
		t.Helper()
		out := w.wantOK(w.call(role, user, "get_my_schedule", map[string]interface{}{"days_ahead": 7}))
		var got []string
		for _, row := range out["live_sessions"].([]map[string]interface{}) {
			if row["live_session_id"] == inWindow.ID && (row["class_name"] != class.Name || row["teacher_id"] != w.teacher.ID || row["date"] != "2026-11-27" || row["weekday"] != "Thứ Sáu") {
				t.Fatalf("buổi live phải kèm lớp, giảng viên và ngày giờ Việt Nam, nhận %s", aiToolJSON(row))
			}
			got = append(got, row["title"].(string))
		}
		return got
	}
	if got := titles("STUDENT", w.child); len(got) != 1 || got[0] != "Buổi 23" {
		t.Fatalf("học viên của lớp phải thấy đúng buổi live trong khoảng ngày, nhận %v", got)
	}
	if got := titles("TEACHER", w.teacher); len(got) != 1 || got[0] != "Buổi 23" {
		t.Fatalf("giảng viên chủ buổi phải thấy buổi live của mình, nhận %v", got)
	}
	if got := titles("STUDENT", w.other); len(got) != 0 {
		t.Fatalf("người ngoài lớp không được thấy buổi live của lớp khác, nhận %v", got)
	}
}

// Buổi lớp trong "buổi học gần đây" ghi rõ buổi đã diễn ra chưa và học viên có tham gia không theo điểm danh thật:
// buổi mới lên lịch và buổi chưa điểm danh không bao giờ được coi là "đã tham gia".
func TestAITools_MyRecentLearning_StatesSessionStatusAndAttendanceExplicitly(t *testing.T) {
	w := newAIToolWorld(t)
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))
	class := w.class("Lớp Toán 8A", "active", nil)
	attended := w.session(class, 1, ictDay(11, 23), model.AttendancePresent)
	missed := w.session(class, 2, ictDay(11, 24), model.AttendanceAbsent)
	unmarked := w.session(class, 3, ictDay(11, 22), "")
	w.must(w.db.Model(&model.ClassSession{}).Where("id = ?", missed.ID).Update("substitute_teacher_id", w.other.ID).Error)
	cancelled := model.ClassSession{ClassID: class.ID, SessionNumber: 4, Date: ictDay(11, 25), StartTime: "19:00", EndTime: "20:30", Status: model.SessionCancelled}
	w.must(w.db.Create(&cancelled).Error)

	out := w.wantOK(w.call("STUDENT", w.child, "get_my_recent_learning", nil))
	byID := map[uuid.UUID]map[string]interface{}{}
	for _, row := range out["class_sessions"].([]map[string]interface{}) {
		if _, old := row["status"]; old {
			t.Fatalf("trạng thái buổi phải nằm ở session_status, không ở status chung chung: %s", aiToolJSON(row))
		}
		byID[row["session_id"].(uuid.UUID)] = row
	}
	// 22/11/2026 là Chủ nhật, 23/11 là Thứ Hai; buổi có người dạy thay kèm tên người đó.
	if byID[unmarked.ID]["weekday"] != "Chủ nhật" || byID[attended.ID]["weekday"] != "Thứ Hai" ||
		byID[missed.ID]["substitute_teacher_name"] != w.other.UserName || byID[attended.ID]["substitute_teacher_name"] != nil {
		t.Fatalf("buổi lớp phải kèm thứ tiếng Việt và tên người dạy thay, nhận %s", aiToolJSON(out["class_sessions"]))
	}
	if byID[cancelled.ID] != nil || len(byID) != 3 {
		t.Fatalf("buổi đã huỷ không nằm trong các buổi đã học, nhận %s", aiToolJSON(out["class_sessions"]))
	}
	want := []struct {
		name            string
		id              uuid.UUID
		status, attends string
	}{
		{"đã diễn ra, có mặt", attended.ID, "completed", "yes"},
		{"đã diễn ra, vắng", missed.ID, "completed", "no"},
		{"đã diễn ra, chưa điểm danh", unmarked.ID, "completed", "unknown"},
	}
	for _, tc := range want {
		row := byID[tc.id]
		if row == nil || row["session_status"] != tc.status || row["attended"] != tc.attends || row["session_status_label"] == "" || row["attendance_label"] == "" {
			t.Fatalf("%s: muốn session_status=%s attended=%s, nhận %s", tc.name, tc.status, tc.attends, aiToolJSON(row))
		}
	}
	// Buổi mới lên lịch (chưa tới giờ) và buổi không được xem chuyên cần: nhãn rõ ràng, không bao giờ là "đã tham gia".
	rows := []map[string]interface{}{{"session_id": attended.ID, "status": "scheduled"}, {"session_id": missed.ID, "status": "completed"}}
	w.tools.markClassSessions(w.ctx, w.child.ID, rows, false)
	if rows[0]["session_status_label"] != "Chưa diễn ra (mới lên lịch)" || rows[0]["attended"] != "unknown" || rows[1]["attended"] != "unknown" {
		t.Fatalf("không được xem chuyên cần thì mọi buổi là unknown, buổi mới lên lịch có nhãn chưa diễn ra, nhận %s", aiToolJSON(rows))
	}
}

// Lọc bài tập theo trạng thái không làm bài ở trạng thái khác biến mất: bài đã nộp thử vẫn được liệt kê riêng.
func TestAITools_MyAssignments_OtherStatusesStayVisible(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp SQL", "active", nil)
	due := parentChildNow.Add(48 * time.Hour)
	w.assignment(class, "Bài chưa làm", &due, true)
	tried := w.assignment(class, "Top 5 sản phẩm bán chạy", &due, true)
	w.submit(tried, model.VerdictWrongAnswer, parentChildNow.Add(-time.Hour))
	w.assignment(class, "Bài chưa công bố", &due, false)

	out := w.wantOK(w.call("STUDENT", w.child, "get_my_assignments", map[string]interface{}{"status": "pending"}))
	rows, others := out["assignments"].([]map[string]interface{}), out["other_assignments"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["title"] != "Bài chưa làm" || len(others) != 1 || others[0]["title"] != tried.Title ||
		others[0]["status"] != "submitted" || others[0]["due"] == nil || out["ghi_chu"] == nil {
		t.Fatalf("lọc pending: bài đã nộp thử phải nằm ở other_assignments kèm hạn nộp, nhận %s", aiToolJSON(out))
	}
	w.wantNoLeak(out, "Bài chưa công bố", "STARTER_SECRET", "CHILD_CODE_SECRET")

	all := w.wantOK(w.call("STUDENT", w.child, "get_my_assignments", map[string]interface{}{"status": "all"}))
	if len(all["assignments"].([]map[string]interface{})) != 2 || all["other_assignments"] != nil {
		t.Fatalf("status=all phải liệt kê cả hai bài trong danh sách chính, nhận %s", aiToolJSON(all))
	}
	// Học viên khác không thấy bài của lớp mình không học.
	stranger := w.wantOK(w.call("STUDENT", w.other, "get_my_assignments", map[string]interface{}{"status": "all"}))
	if len(stranger["assignments"].([]map[string]interface{})) != 0 {
		t.Fatalf("người ngoài lớp không được thấy bài tập của lớp, nhận %s", aiToolJSON(stranger))
	}
}
