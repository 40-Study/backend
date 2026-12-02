package service

// Postgres thật: lịch dạy của giảng viên. Quyền đọc/ghi điểm danh tách riêng (schedule_session_access.go), trạng thái buổi suy ra từ
// giờ kết thúc dùng chung cho chi tiết/danh sách/thời khoá biểu (schedule_session_status.go), buổi dạy thay hiện trong thời khoá
// biểu của người dạy thay (schedule_timetable_teacher.go). Bỏ nhánh vai ở sessionAccess thì ma trận quyền ĐỎ; để một đường đọc dùng
// cột status thô thì ca "ba nơi cùng trạng thái" ĐỎ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type teacherScheduleEnv struct {
	*s4ClassEnv
	svc                   *ScheduleService
	assistant, substitute model.User
}

func newTeacherScheduleEnv(t *testing.T) *teacherScheduleEnv {
	e := &teacherScheduleEnv{s4ClassEnv: newS4ClassEnv(t)}
	e.svc = newS5ScheduleSvc(e.s4ClassEnv)
	e.assistant, e.substitute = e.f.user("assistant"), e.f.user("substitute")
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.assistant.ID, ClassID: e.class.ID, Role: "assistant"})
	return e
}

// ictDay: ngày theo giờ Việt Nam lệch offset ngày so với hôm nay, ở dạng cột date (nửa đêm UTC).
func ictDateOffset(offset int) time.Time {
	n := time.Now().In(sessionDayZone).AddDate(0, 0, offset)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func (e *teacherScheduleEnv) session(t *testing.T, day time.Time, start, end string, substitute *model.User) model.ClassSession {
	t.Helper()
	var n int64
	e.f.db.Model(&model.ClassSession{}).Where("class_id = ?", e.class.ID).Count(&n)
	s := model.ClassSession{ClassID: e.class.ID, SessionNumber: int(n) + 1, Date: day, StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end), Status: model.SessionScheduled}
	if substitute != nil {
		s.SubstituteTeacherID = &substitute.ID
	}
	mustCreate(t, e.f.db, &s)
	return s
}

// enrolled: học viên mới đang học lớp (mỗi lần ghi điểm danh một người để không vướng "đã điểm danh").
func (e *teacherScheduleEnv) enrolled(t *testing.T) model.User {
	t.Helper()
	u := e.f.user("student")
	mustCreate(t, e.f.db, &model.StudentClass{StudentID: u.ID, ClassID: e.class.ID, Status: "active"})
	return u
}

func TestEffectiveSessionStatus_FollowsEndTimeInVietnamTime(t *testing.T) {
	day := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	mk := func(status model.ClassSessionStatus) *model.ClassSession {
		return &model.ClassSession{Date: day, StartTime: "08:00", EndTime: "09:00", Status: status}
	}
	ict := func(h, m, s int) time.Time { return time.Date(2026, 11, 29, h, m, s, 0, sessionDayZone) }
	cases := []struct {
		name   string
		status model.ClassSessionStatus
		now    time.Time
		want   model.ClassSessionStatus
	}{
		{"trước giờ bắt đầu", model.SessionScheduled, ict(7, 59, 59), model.SessionScheduled},
		{"đúng giờ bắt đầu", model.SessionScheduled, ict(8, 0, 0), model.SessionInProgress},
		{"trước giờ kết thúc một giây", model.SessionScheduled, ict(8, 59, 59), model.SessionInProgress},
		{"đúng giờ kết thúc", model.SessionScheduled, ict(9, 0, 0), model.SessionCompleted},
		{"đã lưu in_progress nhưng quá giờ", model.SessionInProgress, ict(10, 0, 0), model.SessionCompleted},
		{"hôm sau", model.SessionScheduled, ict(9, 0, 0).AddDate(0, 0, 1), model.SessionCompleted},
		{"đã huỷ giữ nguyên", model.SessionCancelled, ict(10, 0, 0), model.SessionCancelled},
		{"đã hoàn tất thủ công giữ nguyên", model.SessionCompleted, ict(7, 0, 0), model.SessionCompleted},
	}
	for _, c := range cases {
		if got := effectiveSessionStatus(mk(c.status), c.now); got != c.want {
			t.Errorf("%s: status=%s, muốn %s", c.name, got, c.want)
		}
	}
	// Giờ hỏng: giữ trạng thái đã lưu, không bịa mốc giờ.
	bad := &model.ClassSession{Date: day, StartTime: "xx", EndTime: "yy", Status: model.SessionScheduled}
	if got := effectiveSessionStatus(bad, ict(23, 0, 0)); got != model.SessionScheduled {
		t.Errorf("giờ hỏng: status=%s, muốn giữ scheduled", got)
	}
}

// Buổi đã qua giờ kết thúc mà cột status vẫn 'scheduled': chi tiết, danh sách buổi của lớp và thời khoá biểu cùng trả completed,
// và cùng nói đủ hay thiếu điểm danh (học viên đã rời lớp không làm "đủ" giả).
func TestTeacherSchedule_EndedSessionIsCompletedEverywhereWithAttendanceProgress(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	ended := e.session(t, ictDateOffset(-1), "08:00", "09:00", nil)
	s2 := e.enrolled(t) // cùng e.student là hai học viên đang học
	left := e.f.user("left")
	mustCreate(t, e.f.db, &model.StudentClass{StudentID: left.ID, ClassID: e.class.ID, Status: "dropped"})
	mustCreate(t, e.f.db, &model.SessionAttendance{SessionID: ended.ID, StudentID: left.ID, Status: model.AttendancePresent})
	mustCreate(t, e.f.db, &model.SessionAttendance{SessionID: ended.ID, StudentID: e.student.ID, Status: model.AttendancePresent})

	for _, expectMarked := range []int{1, 2} {
		check := func(when string, status string, students, marked int, complete bool) {
			t.Helper()
			if status != string(model.SessionCompleted) || students != 2 || marked != expectMarked || complete != (expectMarked == 2) {
				t.Errorf("%s: status=%s student_count=%d attendance_count=%d complete=%v (muốn đã điểm danh %d/2)", when, status, students, marked, complete, expectMarked)
			}
		}
		if expectMarked == 2 {
			mustCreate(t, e.f.db, &model.SessionAttendance{SessionID: ended.ID, StudentID: s2.ID, Status: model.AttendanceLate})
		}
		detail, err := e.svc.GetSessionByID(ctx, ended.ID, e.coTeacher.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		check("chi tiết", detail.Status, detail.StudentCount, detail.AttendanceCount, detail.AttendanceComplete)

		list, err := e.svc.GetSessionsByClass(ctx, e.class.ID, e.coTeacher.ID, false, 1, 20, repository.SessionListOptions{})
		if err != nil || len(list.Data) != 1 {
			t.Fatalf("danh sách buổi: %v (%d dòng)", err, len(list.Data))
		}
		check("danh sách", list.Data[0].Status, list.Data[0].StudentCount, list.Data[0].AttendanceCount, list.Data[0].AttendanceComplete)

		tt, err := e.svc.GetMyTimetableWithSessions(ctx, e.coTeacher.ID, "TEACHER", ictDateOffset(-3), ictDateOffset(3), dto.TimetableOrgFilter{})
		if err != nil || len(tt.Entries) != 1 {
			t.Fatalf("thời khoá biểu: %v (%d mục)", err, len(tt.Entries))
		}
		en := tt.Entries[0]
		check("thời khoá biểu", en.Status, *en.StudentCount, *en.AttendanceCount, *en.AttendanceComplete)
		if en.TeacherRole != "primary" {
			t.Errorf("teacher_role=%q, muốn primary", en.TeacherRole)
		}
	}
	var stored model.ClassSession
	e.f.db.First(&stored, "id = ?", ended.ID)
	if stored.Status != model.SessionScheduled {
		t.Fatalf("đọc không được ghi lại cột status: %s", stored.Status)
	}
}

func TestTeacherSchedule_AttendanceReadAndWriteAreSeparate(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	// Cả ngày hôm nay (00:00-23:59) để buổi luôn đã bắt đầu, bất kể giờ chạy test.
	today := e.session(t, ictDateOffset(0), "00:00", "23:59", &e.substitute)
	otherToday := e.session(t, ictDateOffset(0), "00:00", "23:59", nil) // người dạy thay không được chỉ định ở buổi này

	type actor struct {
		name    string
		user    model.User
		isAdmin bool
		session model.ClassSession
		read    bool
		write   bool
	}
	actors := []actor{
		{"giảng viên chính", e.coTeacher, false, today, true, true},
		{"trợ giảng", e.assistant, false, today, true, false},
		{"người dạy thay của buổi", e.substitute, false, today, true, true},
		{"người dạy thay ở buổi khác", e.substitute, false, otherToday, false, false},
		{"admin", e.admin, true, today, true, true},
		{"người tạo lớp không được phân công", e.creator, false, today, true, false},
		{"chủ khoá không được phân công", e.owner, false, today, true, false},
		{"giảng viên lạ", e.stranger, false, today, false, false},
		{"học viên trong lớp", e.student, false, today, false, false},
	}
	for _, a := range actors {
		_, err := e.svc.GetSessionAttendances(ctx, a.session.ID, a.user.ID, a.isAdmin)
		if a.read && err != nil || !a.read && !errors.Is(err, ErrAttendanceReadForbidden) {
			t.Errorf("%s đọc: err=%v, muốn đọc được=%v", a.name, err, a.read)
		}
		student := e.enrolled(t)
		_, err = e.svc.MarkAttendance(ctx, a.session.ID, dto.MarkAttendanceDTO{StudentID: student.ID.String(), Status: "present"}, a.user.ID, a.isAdmin)
		switch {
		case a.write && err != nil:
			t.Errorf("%s ghi: %v", a.name, err)
		case !a.write && a.read && !errors.Is(err, ErrAttendanceWriteForbidden):
			t.Errorf("%s ghi: err=%v, muốn ErrAttendanceWriteForbidden", a.name, err)
		case !a.write && !a.read && !errors.Is(err, ErrAttendanceReadForbidden):
			t.Errorf("%s ghi: err=%v, muốn ErrAttendanceReadForbidden", a.name, err)
		}
		var n int64
		e.f.db.Model(&model.SessionAttendance{}).Where("session_id = ? AND student_id = ?", a.session.ID, student.ID).Count(&n)
		if want := a.write; (n == 1) != want {
			t.Errorf("%s: dòng điểm danh được ghi=%d, muốn ghi=%v", a.name, n, want)
		}
	}
	if _, err := e.svc.GetSessionAttendances(ctx, uuid.New(), e.coTeacher.ID, false); !errors.Is(err, ErrClassSessionNotFound) {
		t.Errorf("buổi không tồn tại: err=%v, muốn ErrClassSessionNotFound", err)
	}
}

// Ghi sớm bị từ chối; từ ngày của buổi ghi được; bổ sung sau khi buổi kết thúc chỉ vai đủ quyền (chính, dạy thay, admin).
func TestTeacherSchedule_AttendanceTimingAndLateAdditions(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	// Ngày mai 00:00: chưa tới giờ bắt đầu nhưng cửa sổ của người dạy thay (24 giờ trước) đã mở từ 00:00 hôm nay, nên mọi giờ chạy
	// test đều đúng; hôm qua 08:00-09:00: đã kết thúc, còn trong thời hạn bổ sung (48 giờ sau).
	future := e.session(t, ictDateOffset(1), "00:00", "01:00", &e.substitute)
	ended := e.session(t, ictDateOffset(-1), "08:00", "09:00", &e.substitute)

	for _, who := range []struct {
		name string
		id   model.User
	}{{"giảng viên chính", e.coTeacher}, {"người dạy thay", e.substitute}} {
		student := e.enrolled(t)
		in := dto.MarkAttendanceDTO{StudentID: student.ID.String(), Status: "present"}
		if _, err := e.svc.MarkAttendance(ctx, future.ID, in, who.id.ID, false); !errors.Is(err, ErrSessionNotStarted) {
			t.Errorf("%s ghi buổi chưa tới: err=%v, muốn ErrSessionNotStarted", who.name, err)
		}
		if _, err := e.svc.MarkAttendance(ctx, ended.ID, in, who.id.ID, false); err != nil {
			t.Errorf("%s bổ sung sau khi kết thúc: %v", who.name, err)
		}
	}
	late := e.enrolled(t)
	_, err := e.svc.MarkAttendance(ctx, ended.ID, dto.MarkAttendanceDTO{StudentID: late.ID.String(), Status: "absent"}, e.assistant.ID, false)
	if !errors.Is(err, ErrAttendanceWriteForbidden) {
		t.Errorf("trợ giảng bổ sung sau khi kết thúc: err=%v, muốn ErrAttendanceWriteForbidden", err)
	}
	// Sửa và ghi hàng loạt đi qua cùng cửa quyền.
	var att model.SessionAttendance
	e.f.db.First(&att, "session_id = ?", ended.ID)
	absent := "absent"
	if _, err := e.svc.UpdateAttendance(ctx, ended.ID, att.ID, dto.UpdateSessionAttendanceDTO{Status: &absent}, e.assistant.ID, false); !errors.Is(err, ErrAttendanceWriteForbidden) {
		t.Errorf("trợ giảng sửa điểm danh: err=%v, muốn ErrAttendanceWriteForbidden", err)
	}
	if _, err := e.svc.UpdateAttendance(ctx, ended.ID, att.ID, dto.UpdateSessionAttendanceDTO{Status: &absent}, e.coTeacher.ID, false); err != nil {
		t.Errorf("giảng viên chính sửa điểm danh: %v", err)
	}
	bulk := dto.BulkMarkAttendanceDTO{Attendances: []dto.MarkAttendanceDTO{{StudentID: late.ID.String(), Status: "present"}}}
	if _, err := e.svc.BulkMarkAttendance(ctx, ended.ID, bulk, e.assistant.ID, false); !errors.Is(err, ErrAttendanceWriteForbidden) {
		t.Errorf("trợ giảng ghi hàng loạt: err=%v, muốn ErrAttendanceWriteForbidden", err)
	}
	if _, err := e.svc.BulkMarkAttendance(ctx, ended.ID, bulk, e.substitute.ID, false); err != nil {
		t.Errorf("người dạy thay ghi hàng loạt: %v", err)
	}
}

func TestTeacherSchedule_SubstituteSeesSessionAndViewerAccess(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	sess := e.session(t, ictDateOffset(0), "00:00", "23:59", &e.substitute) // cả ngày hôm nay: luôn trong cửa sổ

	detail, err := e.svc.GetSessionByID(ctx, sess.ID, e.substitute.ID, false)
	if err != nil {
		t.Fatalf("người dạy thay mở chi tiết buổi: %v", err)
	}
	if detail.Viewer == nil || detail.Viewer.TeacherRole != "substitute" || !detail.Viewer.CanReadAttendance || !detail.Viewer.CanMarkAttendance {
		t.Errorf("viewer của người dạy thay = %+v", detail.Viewer)
	}
	if detail.SubstituteTeacherID == nil || *detail.SubstituteTeacherID != e.substitute.ID {
		t.Errorf("substitute_teacher_id=%v", detail.SubstituteTeacherID)
	}
	asst, err := e.svc.GetSessionByID(ctx, sess.ID, e.assistant.ID, false)
	if err != nil || asst.Viewer.TeacherRole != "assistant" || !asst.Viewer.CanReadAttendance || asst.Viewer.CanMarkAttendance {
		t.Errorf("viewer của trợ giảng = %+v err=%v", asst.Viewer, err)
	}
	if _, err := e.svc.GetSessionByID(ctx, sess.ID, e.stranger.ID, false); !errors.Is(err, ErrClassNotFound) {
		t.Errorf("giảng viên lạ mở chi tiết: err=%v, muốn ErrClassNotFound", err)
	}

	// Thời khoá biểu: người dạy thay thấy buổi (lớp không thuộc teacher_classes của họ) với teacher_role = substitute.
	tt, err := e.svc.GetMyTimetableWithSessions(ctx, e.substitute.ID, "TEACHER", ictDateOffset(0), ictDateOffset(7), dto.TimetableOrgFilter{})
	if err != nil || len(tt.Entries) != 1 {
		t.Fatalf("thời khoá biểu của người dạy thay: %v (%d mục)", err, len(tt.Entries))
	}
	if en := tt.Entries[0]; en.TeacherRole != "substitute" || en.SessionID == nil || *en.SessionID != sess.ID || en.ClassName == "" {
		t.Errorf("mục dạy thay = %+v", en)
	}
	// Người dạy thay đồng thời là trợ giảng của lớp: buổi này vẫn là substitute, buổi khác của lớp là assistant.
	mustCreate(t, e.f.db, &model.TeacherClass{TeacherID: e.substitute.ID, ClassID: e.class.ID, Role: "assistant"})
	other := e.session(t, ictDateOffset(2), "08:00", "09:00", nil)
	tt, err = e.svc.GetMyTimetableWithSessions(ctx, e.substitute.ID, "TEACHER", ictDateOffset(0), ictDateOffset(7), dto.TimetableOrgFilter{})
	if err != nil || len(tt.Entries) != 2 {
		t.Fatalf("thời khoá biểu hai buổi: %v (%d mục)", err, len(tt.Entries))
	}
	for _, en := range tt.Entries {
		want := "assistant"
		if *en.SessionID == sess.ID {
			want = "substitute"
		}
		if en.TeacherRole != want {
			t.Errorf("buổi %v: teacher_role=%q, muốn %q", *en.SessionID == other.ID, en.TeacherRole, want)
		}
	}
	// Học viên (còn ghi danh khoá của lớp) không có teacher_role.
	enrollInCourse(t, e.f.db, e.student.ID, e.course.ID)
	st, err := e.svc.GetMyTimetableWithSessions(ctx, e.student.ID, "STUDENT", ictDateOffset(0), ictDateOffset(7), dto.TimetableOrgFilter{})
	if err != nil || len(st.Entries) == 0 || st.Entries[0].TeacherRole != "" || st.Entries[0].StudentCount != nil {
		t.Errorf("học viên không được thấy vai/tiến độ của giảng viên: %+v err=%v", st.Entries, err)
	}
}

// Chủ/quản trị tổ chức là quản trị viên của lớp nên đọc và ghi được điểm danh; người ngoài tổ chức không có quyền nào.
func TestTeacherSchedule_OrgOwnerReadsAndWritesAttendance(t *testing.T) {
	e := newR5ClassEnv(t)
	ctx := context.Background()
	class := e.classInOrgA(t)
	sess := model.ClassSession{ClassID: class.ID, SessionNumber: 1, Date: ictDateOffset(0), StartTime: "00:00", EndTime: "23:59", Status: model.SessionScheduled}
	mustCreate(t, e.db, &sess)

	if _, err := e.schedule.GetSessionAttendances(ctx, sess.ID, e.ownerA.ID, false); err != nil {
		t.Errorf("chủ tổ chức đọc điểm danh: %v", err)
	}
	in := dto.MarkAttendanceDTO{StudentID: e.student.ID.String(), Status: "present"}
	if _, err := e.schedule.MarkAttendance(ctx, sess.ID, in, e.ownerA.ID, false); err != nil {
		t.Errorf("chủ tổ chức ghi điểm danh: %v", err)
	}
	got, err := e.schedule.GetSessionByID(ctx, sess.ID, e.ownerA.ID, false)
	if err != nil || got.Viewer == nil || !got.Viewer.CanReadAttendance || !got.Viewer.CanMarkAttendance {
		t.Errorf("viewer của chủ tổ chức = %+v err=%v, muốn đọc và ghi được", got, err)
	}
	for _, outsider := range []model.User{e.ownerB, e.memberA} {
		if _, err := e.schedule.GetSessionAttendances(ctx, sess.ID, outsider.ID, false); !errors.Is(err, ErrAttendanceReadForbidden) {
			t.Errorf("người ngoài đọc điểm danh: err=%v, muốn ErrAttendanceReadForbidden", err)
		}
		if _, err := e.schedule.MarkAttendance(ctx, sess.ID, in, outsider.ID, false); !errors.Is(err, ErrAttendanceReadForbidden) {
			t.Errorf("người ngoài ghi điểm danh: err=%v, muốn ErrAttendanceReadForbidden", err)
		}
	}
}

// Ghi điểm danh tính theo GIỜ bắt đầu (giờ Việt Nam), không theo ngày; sau khi kết thúc vẫn ghi được.
func TestRequireSessionStarted_ExactStartTimeVietnam(t *testing.T) {
	day := time.Date(2031, 3, 3, 0, 0, 0, 0, time.UTC)
	sess := &model.ClassSession{Date: day, StartTime: "19:00", EndTime: "21:00"}
	at := func(h, m int) time.Time { return time.Date(2031, 3, 3, h, m, 0, 0, sessionDayZone) }
	cases := []struct {
		name string
		now  time.Time
		want error
	}{
		{"sáng cùng ngày, chưa tới giờ", at(8, 0), ErrSessionNotStarted},
		{"một phút trước giờ bắt đầu", at(18, 59), ErrSessionNotStarted},
		{"đúng giờ bắt đầu", at(19, 0), nil},
		{"giữa buổi", at(20, 0), nil},
		{"sau khi kết thúc", at(23, 0), nil},
		{"hôm sau", at(8, 0).AddDate(0, 0, 1), nil},
		{"hôm trước", at(8, 0).AddDate(0, 0, -1), ErrSessionNotStarted},
		// 12:30 UTC = 19:30 ICT: đã qua giờ bắt đầu theo giờ Việt Nam dù đồng hồ UTC còn là 12:30.
		{"múi giờ UTC quy về ICT", time.Date(2031, 3, 3, 12, 30, 0, 0, time.UTC), nil},
		{"UTC trước 19:00 ICT", time.Date(2031, 3, 3, 11, 30, 0, 0, time.UTC), ErrSessionNotStarted},
	}
	for _, c := range cases {
		if err := requireSessionStarted(sess, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: err=%v, muốn %v", c.name, err, c.want)
		}
	}
}
