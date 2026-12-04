package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Công cụ quản lý lớp của giảng viên: SQL THẬT, ranh giới sở hữu (giảng viên khác không thấy lớp/học sinh/đơn/ví của mình).

var aiManageTools = []string{"get_class_students", "get_teacher_assignments", "get_class_sessions", "get_absence_requests",
	"get_my_wallet", "get_my_contests", "get_teacher_analytics"}

func (w *aiToolWorld) withManage() {
	w.t.Helper()
	db := w.db
	classes, courses := repository.NewClassRepository(db), repository.NewCourseRepository(db)
	feeRepo := repository.NewPlatformFeeRepository(db)
	w.tools.d.Assignment.SetOrgAccess(NewClassOrgAccess(classes, courses, nil))
	w.tools.SetTeacherManage(AITeacherManageDeps{
		Absences: NewAbsenceRequestService(db, repository.NewParentStudentRepository(db), repository.NewScheduleRepository(db), classes, courses, nil, nil),
		Wallet:   NewWalletService(repository.NewWalletRepository(db), repository.NewTeacherProfileRepository(db), decimal.NewFromInt(100000)),
		Fees:     NewPlatformFeeService(feeRepo, NewPlatformFeeLock(feeRepo), nil, nil),
		Contests: NewContestService(repository.NewContestRepository(db), nil, nil, repository.NewEnrollmentRepository(db)),
		Analytics: NewAnalyticsService(repository.NewAnalyticsRepository(db), repository.NewParticipantRepository(db), repository.NewSubmissionRepository(db),
			repository.NewAssignmentRepository(db), repository.NewLivestreamRepository(db), classes, courses),
		Contacts: NewTeacherContactService(repository.NewTeacherReachRepository(db), nil),
	})
}

func TestAITools_Manage_RolesOtherThanTeacherAreRefused(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	for _, tool := range aiManageTools {
		for _, role := range []string{"STUDENT", "PARENT", "ADMIN"} {
			w.wantCode(w.call(role, w.child, tool, nil), AIToolPermissionDenied)
		}
	}
}

func TestAITools_Manage_StudentsSessionsAssignmentsOnlyForTheClassTeacher(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	class := w.class("Lớp Lý 9B", "active", nil)
	w.grade(class, nil, 8, 10, parentChildNow)
	w.session(class, 1, ictDay(11, 18), model.AttendancePresent)
	w.session(class, 2, ictDay(11, 20), model.AttendanceAbsent)
	w.session(class, 3, ictDay(12, 2), "")
	due := parentChildNow.Add(48 * time.Hour)
	a := w.assignment(class, "Bài về nhà số 1", &due, true)
	w.submit(a, model.VerdictAccepted, parentChildNow.Add(-time.Hour))
	args := map[string]interface{}{"class_id": class.ID.String()}
	outsider := w.user("t2", "TEACHER")

	students := w.wantOK(w.call("TEACHER", w.teacher, "get_class_students", args))["students"].([]map[string]interface{})
	if len(students) != 1 || students[0]["name"] != w.child.UserName && students[0]["student_id"] != w.child.ID ||
		students[0]["average_percentage"] != 80.0 || students[0]["present"] != 1 || students[0]["absent"] != 1 {
		t.Fatalf("roster sai: %s", aiToolJSON(students))
	}
	sessions := w.wantOK(w.call("TEACHER", w.teacher, "get_class_sessions", args))
	if len(sessions["recent_past_sessions"].([]map[string]interface{})) != 2 || len(sessions["upcoming_sessions"].([]map[string]interface{})) != 1 {
		t.Fatalf("buổi học sai: %s", aiToolJSON(sessions))
	}
	rows := w.wantOK(w.call("TEACHER", w.teacher, "get_teacher_assignments", args))["assignments"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["submitted_count"] != int64(1) || rows[0]["student_count"] != int64(1) {
		t.Fatalf("bài tập sai: %s", aiToolJSON(rows))
	}

	for _, tool := range []string{"get_class_students", "get_teacher_assignments", "get_class_sessions", "get_absence_requests"} {
		denied := w.call("TEACHER", outsider, tool, args)
		w.wantCode(denied, AIToolPermissionDenied)
		w.wantNoLeak(denied, class.Name, w.child.UserName, "Bài về nhà số 1")
	}
	none := w.wantOK(w.call("TEACHER", outsider, "get_teacher_assignments", nil))["assignments"].([]map[string]interface{})
	if len(none) != 0 {
		t.Fatalf("giảng viên khác không được thấy bài tập của lớp này: %s", aiToolJSON(none))
	}
	w.wantNoLeak(students, w.child.Email, "40study.test", "password")
}

func TestAITools_Manage_AbsenceRequestsAreScopedToTheTeachersClasses(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	class := w.class("Lớp Hoá 8C", "active", nil)
	sess := w.session(class, 1, ictDay(12, 3), "")
	w.must(w.db.Create(&model.AbsenceRequest{ParentUserID: &w.parent.ID, StudentUserID: w.child.ID, SessionID: sess.ID, Reason: "Con bị ốm", Status: "pending"}).Error)
	outsider := w.user("t2", "TEACHER")

	got := w.wantOK(w.call("TEACHER", w.teacher, "get_absence_requests", nil))["requests"].([]map[string]interface{})
	if len(got) != 1 || got[0]["reason"] != "Con bị ốm" || got[0]["status"] != "pending" {
		t.Fatalf("đơn xin nghỉ sai: %s", aiToolJSON(got))
	}
	w.wantNoLeak(got, w.parent.Email, w.parent.UserName, "40study.test")
	if other := w.wantOK(w.call("TEACHER", outsider, "get_absence_requests", nil))["requests"].([]map[string]interface{}); len(other) != 0 {
		t.Fatalf("giảng viên khác không được thấy đơn của lớp này: %s", aiToolJSON(other))
	}
	if approved := w.wantOK(w.call("TEACHER", w.teacher, "get_absence_requests", map[string]interface{}{"status": "approved"}))["requests"].([]map[string]interface{}); len(approved) != 0 {
		t.Fatalf("lọc approved phải rỗng: %s", aiToolJSON(approved))
	}
}

func TestAITools_Manage_WalletAndContestsAreOnlyTheCallersOwn(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	start := parentChildNow.Add(24 * time.Hour)
	mine := model.Contest{Title: "Cuộc thi Toán nhanh", Slug: "ai-manage-" + uuid.NewString()[:8], Type: "QUIZ", Status: "PUBLISHED",
		StartTime: start, EndTime: start.Add(2 * time.Hour), CreatedBy: w.teacher.ID, IsPublic: true}
	w.must(w.db.Create(&mine).Error)
	outsider := w.user("t2", "TEACHER")

	got := w.wantOK(w.call("TEACHER", w.teacher, "get_my_contests", nil))["contests"].([]map[string]interface{})
	if len(got) != 1 || got[0]["title"] != "Cuộc thi Toán nhanh" {
		t.Fatalf("cuộc thi của tôi sai: %s", aiToolJSON(got))
	}
	w.wantNoLeak(got, w.teacher.Email, "40study.test")
	if other := w.wantOK(w.call("TEACHER", outsider, "get_my_contests", nil))["contests"].([]map[string]interface{}); len(other) != 0 {
		t.Fatalf("giảng viên khác không được thấy cuộc thi của tôi: %s", aiToolJSON(other))
	}

	wallet := w.wantOK(w.call("TEACHER", w.teacher, "get_my_wallet", nil))
	if _, ok := wallet["wallet"].(map[string]interface{}); !ok {
		t.Fatalf("thiếu ví: %s", aiToolJSON(wallet))
	}
	body := strings.ToLower(aiToolJSON(wallet))
	for _, banned := range []string{"bank_name", "bank_account", "payment_code", "bank_transfer"} {
		if strings.Contains(body, banned) {
			t.Fatalf("ví làm lộ %q: %s", banned, body)
		}
	}
}

func TestAITools_Manage_AnalyticsRequireManagingTheAssignment(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	class := w.class("Lớp Tin 7A", "active", nil)
	a := w.assignment(class, "Bài phân tích", nil, true)
	args := map[string]interface{}{"assignment_id": a.ID.String()}
	outsider := w.user("t2", "TEACHER")

	got := w.wantOK(w.call("TEACHER", w.teacher, "get_teacher_analytics", args))
	if got["kind"] != "assignment" {
		t.Fatalf("thống kê sai: %s", aiToolJSON(got))
	}
	res := w.call("TEACHER", outsider, "get_teacher_analytics", args)
	if res.OK || res.Error == nil || (res.Error.Code != AIToolPermissionDenied && res.Error.Code != AIToolNotFound) {
		t.Fatalf("giảng viên khác phải bị từ chối, nhận %+v", res)
	}
	w.wantNoLeak(res, "Bài phân tích")
	w.wantCode(w.call("TEACHER", w.teacher, "get_teacher_analytics", nil), AIToolInvalidArgs)
}

func TestAITools_Manage_TeacherActionsOnlyForOwnTargets(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	class := w.class("Lớp Văn 6D", "active", nil)
	sess := w.session(class, 1, ictDay(12, 3), "")
	due := parentChildNow.Add(48 * time.Hour)
	a := w.assignment(class, "Bài chấm tay", &due, true)
	req := model.AbsenceRequest{ParentUserID: &w.parent.ID, StudentUserID: w.child.ID, SessionID: sess.ID, Reason: "Con bị ốm", Status: "pending"}
	w.must(w.db.Create(&req).Error)
	outsider := w.user("t2", "TEACHER")
	stranger := w.user("s2", "STUDENT")

	propose := func(actor model.User, role, kind, target, text string) []map[string]interface{} {
		out := map[string]interface{}{"actions": []interface{}{map[string]interface{}{"kind": kind, "target_id": target, "text": text}}}
		cards := w.tools.ValidateActions(w.ctx, AIActor{UserID: actor.ID, Role: role}, out)
		rows := []map[string]interface{}{}
		for _, c := range cards {
			rows = append(rows, map[string]interface{}{"kind": c.Kind, "label": c.Label, "href": c.Href, "recipient": c.RecipientUserID, "text": c.Text})
		}
		return rows
	}

	mine := map[string]string{
		"message_student":         w.child.ID.String(),
		"open_class":              class.ID.String(),
		"open_grading":            a.ID.String(),
		"open_absence_requests":   req.ID.String(),
		"approve_absence_request": req.ID.String(),
		"reject_absence_request":  req.ID.String(),
	}
	for kind, target := range mine {
		got := propose(w.teacher, "TEACHER", kind, target, "Chào em")
		if len(got) != 1 || got[0]["kind"] != kind || got[0]["href"] == "" {
			t.Fatalf("%s của chính giảng viên phải hợp lệ, nhận %s", kind, aiToolJSON(got))
		}
		if len(propose(outsider, "TEACHER", kind, target, "Chào em")) != 0 {
			t.Fatalf("%s: giảng viên khác không được tạo thẻ cho đích này", kind)
		}
		if len(propose(w.child, "STUDENT", kind, target, "Chào em")) != 0 || len(propose(w.parent, "PARENT", kind, target, "Chào em")) != 0 {
			t.Fatalf("%s: học sinh/phụ huynh không được tạo thẻ giảng viên", kind)
		}
	}
	if got := propose(w.teacher, "TEACHER", "message_student", w.child.ID.String(), ""); len(got) != 0 {
		t.Fatalf("tin nhắn không có nội dung phải bị bỏ: %s", aiToolJSON(got))
	}
	if got := propose(w.teacher, "TEACHER", "message_student", stranger.ID.String(), "Chào"); len(got) != 0 {
		t.Fatalf("học sinh không thuộc lớp của giảng viên không được nhận thẻ: %s", aiToolJSON(got))
	}
	if got := propose(w.teacher, "TEACHER", "approve_absence_request", uuid.NewString(), ""); len(got) != 0 {
		t.Fatalf("đơn không tồn tại phải bị bỏ: %s", aiToolJSON(got))
	}
	// Đơn đã xử lý thì không còn duyệt/từ chối được, nhưng vẫn mở trang xem được.
	w.must(w.db.Model(&req).Update("status", "approved").Error)
	if len(propose(w.teacher, "TEACHER", "approve_absence_request", req.ID.String(), "")) != 0 || len(propose(w.teacher, "TEACHER", "open_absence_requests", req.ID.String(), "")) != 1 {
		t.Fatal("đơn đã duyệt: chỉ còn thẻ mở trang")
	}
}

// Thẻ duyệt/từ chối tra đơn theo id: đơn cũ vẫn có thẻ dù đã có hàng chục đơn mới hơn, và lớp đã lưu trữ thì không có thẻ duyệt.
func TestAITools_Manage_AbsenceCardsLookUpByIDNotByRecentPage(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	class := w.class("Lớp Sử 8A", "active", nil)
	oldest := w.session(class, 1, ictDay(12, 3), "")
	oldReq := model.AbsenceRequest{ParentUserID: &w.parent.ID, StudentUserID: w.child.ID, SessionID: oldest.ID, Reason: "Con ốm", Status: "pending"}
	w.must(w.db.Create(&oldReq).Error)
	w.must(w.db.Model(&oldReq).Update("created_at", time.Now().Add(-72*time.Hour)).Error)
	for n := 2; n < 62; n++ {
		s := w.session(class, n, ictDay(12, 3).AddDate(0, 0, n), "")
		w.must(w.db.Create(&model.AbsenceRequest{ParentUserID: &w.parent.ID, StudentUserID: w.child.ID, SessionID: s.ID, Reason: "Việc nhà", Status: "pending"}).Error)
	}
	propose := func(kind string, id uuid.UUID) int {
		out := map[string]interface{}{"actions": []interface{}{map[string]interface{}{"kind": kind, "target_id": id.String()}}}
		return len(w.tools.ValidateActions(w.ctx, AIActor{UserID: w.teacher.ID, Role: "TEACHER"}, out))
	}
	for _, kind := range []string{"approve_absence_request", "reject_absence_request", "open_absence_requests"} {
		if propose(kind, oldReq.ID) != 1 {
			t.Fatalf("%s: đơn cũ nhất của giảng viên vẫn phải có thẻ", kind)
		}
	}
	w.must(w.db.Model(&model.Class{}).Where("id = ?", class.ID).Update("status", "archived").Error)
	if propose("approve_absence_request", oldReq.ID) != 0 || propose("reject_absence_request", oldReq.ID) != 0 {
		t.Fatal("lớp đã lưu trữ: không có thẻ duyệt/từ chối vì Review sẽ từ chối")
	}
}
