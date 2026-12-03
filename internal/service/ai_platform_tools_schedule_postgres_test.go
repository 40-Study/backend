package service

import (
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
	check("lịch sắp tới", schedule["upcoming_sessions"].([]map[string]interface{}))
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
	if len(rows) != 1 || rows[0]["date"] != "2026-11-24" || rows[0]["teacher_id"] != w.teacher.ID || rows[0]["course_title"] != course.Title {
		t.Fatalf("phải có đúng buổi lớp trong 7 ngày kèm khoá và giảng viên, nhận %s", aiToolJSON(out))
	}
	if _, has := rows[0]["attendance"]; has || out["attendance_hidden"] != true {
		t.Fatalf("thiếu can_view_attendance thì không được kèm trạng thái có mặt/vắng, nhận %s", aiToolJSON(out))
	}
	w.wantNoLeak(out, "absent")

	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_attendance", true).Error)
	out = w.wantOK(w.call("PARENT", w.parent, "get_child_recent_learning", args))
	rows = out["class_sessions"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["attendance"] != "absent" || out["attendance_hidden"] != nil {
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
			if row["live_session_id"] == inWindow.ID && (row["class_name"] != class.Name || row["teacher_id"] != w.teacher.ID || row["date"] != "2026-11-27") {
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
