package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Thẻ hành động có payload: SQL THẬT, mỗi loại thẻ chỉ được tạo cho đích thuộc đúng người đang chat.

const (
	tomorrowStart = "2026-11-26T19:00:00+07:00"
	tomorrowEnd   = "2026-11-26T20:30:00+07:00"
)

func (w *aiToolWorld) cards(actor model.User, role, kind, target, text string, payload map[string]interface{}) []dto.AIChatAction {
	w.t.Helper()
	item := map[string]interface{}{"kind": kind, "target_id": target, "text": text}
	if payload != nil {
		item["payload"] = payload
	}
	return w.tools.ValidateActions(w.ctx, AIActor{UserID: actor.ID, Role: role}, map[string]interface{}{"actions": []interface{}{item}})
}

func (w *aiToolWorld) wantCards(n int, got []dto.AIChatAction, msg string) {
	w.t.Helper()
	if len(got) != n {
		w.t.Fatalf("%s: muốn %d thẻ, nhận %s", msg, n, aiToolJSON(got))
	}
}

// scheduledSession: buổi chưa diễn ra (w.session tạo buổi đã hoàn thành).
func (w *aiToolWorld) scheduledSession(c model.Class, n int, start time.Time) model.ClassSession {
	w.t.Helper()
	s := w.session(c, n, time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, sessionDayZone), "")
	w.must(w.db.Model(&s).Update("status", model.SessionScheduled).Error)
	return s
}

func TestAIActions_MessageParent_OnlyParentsOfTaughtStudents(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, true)
	// Lớp phải gắn khoá (hoặc tổ chức) mới cấp quyền nhắn: lớp cá nhân không khoá không tính (luật của TeacherReach).
	course := w.course(w.teacher, "Toán 7", "published", 0)
	w.class("Lớp Toán 7A", "active", &course.ID)
	outsider, stranger := w.user("t2", "TEACHER"), w.user("p2", "PARENT")
	id := w.parent.ID.String()
	got := w.cards(w.teacher, "TEACHER", "message_parent", id, "Mai lớp nghỉ", nil)
	w.wantCards(1, got, "phụ huynh của học sinh mình dạy")
	if got[0].Text != "Mai lớp nghỉ" || got[0].RecipientUserID != id || got[0].Href != "/messages" {
		t.Fatalf("thẻ nhắn phụ huynh sai: %s", aiToolJSON(got))
	}
	w.wantCards(0, w.cards(outsider, "TEACHER", "message_parent", id, "Chào", nil), "giảng viên khác")
	w.wantCards(0, w.cards(w.teacher, "TEACHER", "message_parent", stranger.ID.String(), "Chào", nil), "phụ huynh không liên kết học sinh nào")
	w.wantCards(0, w.cards(w.teacher, "TEACHER", "message_parent", id, "", nil), "thiếu nội dung")
	w.wantCards(0, w.cards(w.parent, "PARENT", "message_parent", id, "Chào", nil), "phụ huynh không tự tạo thẻ này")
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_contact_teachers", false).Error)
	w.wantCards(0, w.cards(w.teacher, "TEACHER", "message_parent", id, "Chào", nil), "phụ huynh tắt liên hệ giảng viên")
}

func TestAIActions_ClassSession_CreateRescheduleCancelBoundaries(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp Lý 9B", "active", nil)
	outsider := w.user("t2", "TEACHER")
	create := func(actor model.User, role string, payload map[string]interface{}) []dto.AIChatAction {
		return w.cards(actor, role, "create_class_session", class.ID.String(), "", payload)
	}
	got := create(w.teacher, "TEACHER", map[string]interface{}{"start_at": tomorrowStart, "end_at": tomorrowEnd, "title": "Ôn tập"})
	w.wantCards(1, got, "lớp của mình")
	want := map[string]interface{}{"class_id": class.ID.String(), "date": "2026-11-26", "start_time": "19:00", "end_time": "20:30", "topic": "Ôn tập"}
	for k, v := range want {
		if got[0].Payload[k] != v {
			t.Fatalf("payload %s: muốn %v, nhận %s", k, v, aiToolJSON(got[0].Payload))
		}
	}
	// Không múi giờ được hiểu là giờ Việt Nam.
	w.wantCards(1, create(w.teacher, "TEACHER", map[string]interface{}{"start_at": "2026-11-26T19:00:00", "end_at": "2026-11-26T20:30:00"}), "giờ không múi giờ")
	bad := []map[string]interface{}{
		{"start_at": "2026-11-24T19:00:00+07:00", "end_at": "2026-11-24T20:00:00+07:00"}, // quá khứ
		{"start_at": tomorrowEnd, "end_at": tomorrowStart},                               // end trước start
		{"start_at": tomorrowStart, "end_at": tomorrowStart},                             // end = start
		{"start_at": "2026-11-26T06:00:00+07:00", "end_at": "2026-11-26T19:00:00+07:00"}, // dài hơn 12 giờ
		{"start_at": "2026-11-26T22:00:00+07:00", "end_at": "2026-11-27T01:00:00+07:00"}, // qua ngày
		{"start_at": "mai 7 giờ tối", "end_at": tomorrowEnd},
		{"end_at": tomorrowEnd},
	}
	for _, p := range bad {
		w.wantCards(0, create(w.teacher, "TEACHER", p), "giờ không hợp lệ "+aiToolJSON(p))
	}
	ok := map[string]interface{}{"start_at": tomorrowStart, "end_at": tomorrowEnd}
	w.wantCards(0, create(outsider, "TEACHER", ok), "giảng viên không dạy lớp này")
	w.wantCards(0, create(w.child, "STUDENT", ok), "học sinh")
	w.wantCards(0, create(w.parent, "PARENT", ok), "phụ huynh")

	sess := w.scheduledSession(class, 1, time.Date(2026, 11, 27, 19, 0, 0, 0, sessionDayZone))
	reschedule := func(actor model.User, role string, payload map[string]interface{}) []dto.AIChatAction {
		return w.cards(actor, role, "reschedule_class_session", sess.ID.String(), "", payload)
	}
	moved := reschedule(w.teacher, "TEACHER", ok)
	w.wantCards(1, moved, "dời buổi của mình")
	if moved[0].Payload["session_id"] != sess.ID.String() || moved[0].Payload["class_id"] != class.ID.String() || moved[0].Payload["date"] != "2026-11-26" {
		t.Fatalf("payload dời buổi sai: %s", aiToolJSON(moved))
	}
	w.wantCards(0, reschedule(outsider, "TEACHER", ok), "giảng viên khác dời buổi")
	w.wantCards(0, reschedule(w.teacher, "TEACHER", map[string]interface{}{"start_at": "2026-11-20T19:00:00+07:00", "end_at": "2026-11-20T20:00:00+07:00"}), "dời về quá khứ")
	cancel := func(actor model.User, role, id string) []dto.AIChatAction {
		return w.cards(actor, role, "cancel_class_session", id, "", map[string]interface{}{"reason": "Giảng viên bận"})
	}
	cancelled := cancel(w.teacher, "TEACHER", sess.ID.String())
	w.wantCards(1, cancelled, "huỷ buổi của mình")
	if cancelled[0].Payload["cancel_reason"] != "Giảng viên bận" || cancelled[0].Payload["start_time"] != "19:00" || cancelled[0].Payload["session_date"] != "2026-11-27" {
		t.Fatalf("payload huỷ buổi sai: %s", aiToolJSON(cancelled))
	}
	w.wantCards(0, cancel(outsider, "TEACHER", sess.ID.String()), "giảng viên khác huỷ buổi")
	past := w.session(class, 2, ictDay(11, 20), "") // đã hoàn thành
	w.wantCards(0, cancel(w.teacher, "TEACHER", past.ID.String()), "buổi đã qua")
	w.must(w.db.Model(&sess).Update("status", model.SessionCancelled).Error)
	w.wantCards(0, cancel(w.teacher, "TEACHER", sess.ID.String()), "buổi đã huỷ")
	w.wantCards(0, reschedule(w.teacher, "TEACHER", ok), "dời buổi đã huỷ")
	w.wantCards(0, cancel(w.teacher, "TEACHER", uuid.NewString()), "buổi không tồn tại")
	w.must(w.db.Model(&class).Update("status", "archived").Error)
	w.wantCards(0, create(w.teacher, "TEACHER", ok), "lớp đã lưu trữ")
}

func TestAIActions_ExtendDeadline_OnlyOwnAssignmentsAndLaterDates(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp Hoá 8C", "active", nil)
	outsider := w.user("t2", "TEACHER")
	end := parentChildNow.Add(48 * time.Hour) // 27/11 10:00
	a := w.assignment(class, "Bài tuần 3", &end, true)
	extend := func(actor model.User, role, id, due string) []dto.AIChatAction {
		return w.cards(actor, role, "extend_assignment_deadline", id, "", map[string]interface{}{"due_at": due})
	}
	got := extend(w.teacher, "TEACHER", a.ID.String(), "2026-11-30T23:59:00+07:00")
	w.wantCards(1, got, "bài của mình")
	if got[0].Payload["end_time"] != "2026-11-30T23:59:00+07:00" || got[0].Payload["assignment_id"] != a.ID.String() || got[0].Href == "" {
		t.Fatalf("payload dời hạn sai: %s", aiToolJSON(got))
	}
	w.wantCards(0, extend(outsider, "TEACHER", a.ID.String(), "2026-11-30T23:59:00+07:00"), "bài của giảng viên khác")
	w.wantCards(0, extend(w.child, "STUDENT", a.ID.String(), "2026-11-30T23:59:00+07:00"), "học sinh")
	w.wantCards(0, extend(w.teacher, "TEACHER", a.ID.String(), "2026-11-26T10:00:00+07:00"), "hạn mới sớm hơn hạn cũ")
	w.wantCards(0, extend(w.teacher, "TEACHER", a.ID.String(), "2026-11-20T10:00:00+07:00"), "hạn mới ở quá khứ")
	w.wantCards(0, extend(w.teacher, "TEACHER", a.ID.String(), "tuần sau"), "hạn không đọc được")
	w.wantCards(0, extend(w.teacher, "TEACHER", uuid.NewString(), "2026-11-30T23:59:00+07:00"), "bài không tồn tại")
}

func TestAIActions_LeaveRequest_OnlyOwnUpcomingSessions(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp Anh 6A", "active", nil)
	outsider := w.user("t2", "TEACHER")
	sess := w.scheduledSession(class, 1, time.Date(2026, 11, 28, 19, 0, 0, 0, sessionDayZone))
	leave := func(actor model.User, role, id, reason string) []dto.AIChatAction {
		return w.cards(actor, role, "create_leave_request", id, "", map[string]interface{}{"reason": reason})
	}
	got := leave(w.teacher, "TEACHER", sess.ID.String(), "Đi công tác")
	w.wantCards(1, got, "buổi của mình")
	if got[0].Payload["session_id"] != sess.ID.String() || got[0].Payload["reason"] != "Đi công tác" || got[0].Payload["class_id"] != class.ID.String() {
		t.Fatalf("payload xin nghỉ sai: %s", aiToolJSON(got))
	}
	// Lớp cá nhân (không có tổ chức): bản xem trước nói rõ đơn duyệt ngay và buổi có thể bị huỷ; lớp tổ chức thì chờ duyệt.
	if !strings.Contains(got[0].Label, "được duyệt ngay") || !strings.Contains(got[0].Label, "bị huỷ ngay") {
		t.Fatalf("nhãn xin nghỉ lớp cá nhân thiếu hệ quả: %q", got[0].Label)
	}
	if org := leaveRequestConsequence(false); !strings.Contains(org, "chờ tổ chức duyệt") || strings.Contains(org, "huỷ") {
		t.Fatalf("hệ quả lớp tổ chức sai: %q", org)
	}
	w.wantCards(0, leave(outsider, "TEACHER", sess.ID.String(), "Đi công tác"), "giảng viên khác")
	w.wantCards(0, leave(w.teacher, "TEACHER", sess.ID.String(), ""), "thiếu lý do")
	w.wantCards(0, leave(w.child, "STUDENT", sess.ID.String(), "Ốm"), "học sinh")
	w.wantCards(0, leave(w.teacher, "TEACHER", w.session(class, 2, ictDay(11, 20), "").ID.String(), "Ốm"), "buổi đã kết thúc")
	w.must(w.db.Model(&sess).Update("status", model.SessionCancelled).Error)
	w.wantCards(0, leave(w.teacher, "TEACHER", sess.ID.String(), "Ốm"), "buổi đã huỷ")
}

func TestAIActions_PersonalEvent_AllFamilyRolesFutureOnly(t *testing.T) {
	w := newAIToolWorld(t)
	event := map[string]interface{}{"title": "Họp phụ huynh", "start_at": tomorrowStart, "note": "Mang sổ liên lạc"}
	for role, user := range map[string]model.User{"TEACHER": w.teacher, "PARENT": w.parent, "STUDENT": w.child} {
		got := w.cards(user, role, "create_personal_event", "", "", event)
		w.wantCards(1, got, role)
		p := got[0].Payload
		if p["title"] != "Họp phụ huynh" || p["start_time"] != tomorrowStart || p["end_time"] != "2026-11-26T20:00:00+07:00" || p["description"] != "Mang sổ liên lạc" {
			t.Fatalf("%s: payload sự kiện sai: %s", role, aiToolJSON(p))
		}
	}
	w.wantCards(0, w.cards(w.other, "ADMIN", "create_personal_event", "", "", event), "quản trị viên")
	w.wantCards(0, w.cards(w.parent, "PARENT", "create_personal_event", "", "", map[string]interface{}{"title": "Cũ", "start_at": "2026-11-20T09:00:00+07:00"}), "quá khứ")
	w.wantCards(0, w.cards(w.parent, "PARENT", "create_personal_event", "", "", map[string]interface{}{"start_at": tomorrowStart}), "thiếu tiêu đề")
	w.wantCards(0, w.cards(w.parent, "PARENT", "create_personal_event", "", "", map[string]interface{}{"title": "X", "start_at": tomorrowStart, "end_at": "2026-11-26T18:00:00+07:00"}), "end trước start")
	// Hai sự kiện khác giờ không bị gộp thành một thẻ vì cùng kind và không có đích.
	two := w.tools.ValidateActions(w.ctx, AIActor{UserID: w.parent.ID, Role: "PARENT"}, map[string]interface{}{"actions": []interface{}{
		map[string]interface{}{"kind": "create_personal_event", "payload": map[string]interface{}{"title": "A", "start_at": tomorrowStart}},
		map[string]interface{}{"kind": "create_personal_event", "payload": map[string]interface{}{"title": "B", "start_at": "2026-11-27T19:00:00+07:00"}},
		map[string]interface{}{"kind": "create_personal_event", "payload": map[string]interface{}{"title": "A", "start_at": tomorrowStart}},
	}})
	w.wantCards(2, two, "hai sự kiện khác nhau, một bản trùng")
}

func TestAIActions_EvaluationNoteAndTuition_OnlyLinkedChild(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, true)
	unlinked := w.user("p2", "PARENT")
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))
	eval := model.SessionEvaluation{StudentID: w.child.ID, SourceType: "live", SourceSessionID: uuid.New(), SessionTitle: "Buổi 3: Vòng lặp",
		SessionStartedAt: parentChildNow, SessionEndedAt: parentChildNow.Add(time.Hour), OverallScore: 80, PerformanceBand: "good", RiskLevel: "low"}
	w.must(w.db.Create(&eval).Error)
	otherEval := model.SessionEvaluation{StudentID: w.other.ID, SourceType: "live", SourceSessionID: uuid.New(), SessionTitle: "Buổi của bạn khác",
		SessionStartedAt: parentChildNow, SessionEndedAt: parentChildNow.Add(time.Hour), OverallScore: 70, PerformanceBand: "good", RiskLevel: "low"}
	w.must(w.db.Create(&otherEval).Error)
	note := func(actor model.User, role string, evalID uuid.UUID, child model.User, text string) []dto.AIChatAction {
		return w.cards(actor, role, "add_evaluation_note", evalID.String(), text, map[string]interface{}{"child_id": child.ID.String()})
	}
	got := note(w.parent, "PARENT", eval.ID, w.child, "Em cần luyện thêm")
	w.wantCards(1, got, "phụ huynh đã liên kết")
	if got[0].Payload["note"] != "Em cần luyện thêm" || got[0].Payload["child_id"] != w.child.ID.String() || got[0].Payload["evaluation_id"] != eval.ID.String() {
		t.Fatalf("payload ghi chú sai: %s", aiToolJSON(got))
	}
	w.wantCards(0, note(unlinked, "PARENT", eval.ID, w.child, "Chào"), "phụ huynh không liên kết")
	w.wantCards(0, note(w.parent, "PARENT", eval.ID, w.other, "Chào"), "con không liên kết")
	w.wantCards(0, note(w.parent, "PARENT", otherEval.ID, w.child, "Chào"), "phiếu của học sinh khác")
	w.wantCards(0, note(w.parent, "PARENT", eval.ID, w.child, ""), "thiếu lời nhắn")
	w.wantCards(0, note(w.child, "STUDENT", eval.ID, w.child, "Chào"), "học sinh")
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_progress", false).Error)
	w.wantCards(0, note(w.parent, "PARENT", eval.ID, w.child, "Chào"), "không có quyền xem tiến độ")

	w.wantCards(1, w.cards(w.parent, "PARENT", "open_tuition", w.child.ID.String(), "", nil), "học phí của con")
	w.wantCards(0, w.cards(unlinked, "PARENT", "open_tuition", w.child.ID.String(), "", nil), "học phí con người khác")
	w.wantCards(0, w.cards(w.teacher, "TEACHER", "open_tuition", w.child.ID.String(), "", nil), "giảng viên")
}

func TestAITools_Manage_MyContactsOnlyOwnClasses(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	w.link(true, true)
	course := w.course(w.teacher, "Sinh 7", "published", 0)
	class := w.class("Lớp Sinh 7D", "active", &course.ID)
	outsider := w.user("t2", "TEACHER")
	got := w.wantOK(w.call("TEACHER", w.teacher, "get_my_contacts", map[string]interface{}{"kind": "parent"}))
	rows := got["contacts"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["user_id"] != w.parent.ID || rows[0]["kind"] != "parent" || rows[0]["can_message"] != true {
		t.Fatalf("danh bạ phụ huynh sai: %s", aiToolJSON(got))
	}
	if children, _ := rows[0]["children"].([]map[string]interface{}); len(children) != 1 || children[0]["student_id"] != w.child.ID {
		t.Fatalf("thiếu con của phụ huynh: %s", aiToolJSON(rows))
	}
	// Phụ huynh mang tên lớp của con (danh bạ chỉ cho tên con), để phân biệt phụ huynh của hai bạn trùng tên khác lớp.
	parentClasses, _ := rows[0]["classes"].([]map[string]interface{})
	kids, _ := rows[0]["children"].([]map[string]interface{})
	kidClasses, _ := kids[0]["classes"].([]map[string]interface{})
	if len(parentClasses) != 1 || parentClasses[0]["class_id"] != class.ID || parentClasses[0]["class_name"] != "Lớp Sinh 7D" ||
		len(kidClasses) != 1 || kidClasses[0]["class_name"] != "Lớp Sinh 7D" {
		t.Fatalf("phụ huynh và con phải kèm tên lớp: %s", aiToolJSON(rows))
	}
	w.wantNoLeak(got, w.parent.Email, w.child.Email, "@")
	if all := w.wantOK(w.call("TEACHER", w.teacher, "get_my_contacts", map[string]interface{}{"class_id": class.ID.String()}))["contacts"].([]map[string]interface{}); len(all) != 2 {
		t.Fatalf("lớp có 1 học sinh và 1 phụ huynh, nhận %s", aiToolJSON(all))
	}
	if mine := w.wantOK(w.call("TEACHER", outsider, "get_my_contacts", nil))["contacts"].([]map[string]interface{}); len(mine) != 0 {
		t.Fatalf("giảng viên khác không được thấy danh bạ của lớp này: %s", aiToolJSON(mine))
	}
	w.wantCode(w.call("TEACHER", outsider, "get_my_contacts", map[string]interface{}{"class_id": class.ID.String()}), AIToolPermissionDenied)
	for _, role := range []string{"STUDENT", "PARENT", "ADMIN"} {
		w.wantCode(w.call(role, w.child, "get_my_contacts", nil), AIToolPermissionDenied)
	}
}

// get_child_recent_learning trả evaluation_id của từng phiếu (đầu vào của thẻ add_evaluation_note), chỉ cho phụ huynh đã liên kết
// và chỉ phiếu của đúng con đó.
func TestAITools_ChildRecentLearning_ExposesEvaluationIDOnlyForLinkedChild(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, true)
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))
	unlinked := w.user("p2", "PARENT")
	ended := parentChildNow.Add(-24 * time.Hour)
	mk := func(student model.User, title string) model.SessionEvaluation {
		e := model.SessionEvaluation{StudentID: student.ID, SourceType: model.SessionEvalSourceVideo, SourceSessionID: uuid.New(), SessionTitle: title,
			SessionStartedAt: ended.Add(-time.Hour), SessionEndedAt: ended, OverallScore: 80, PerformanceBand: "good", RiskLevel: "low"}
		w.must(w.db.Create(&e).Error)
		return e
	}
	mine, theirs := mk(w.child, "Video của con"), mk(w.other, "Video của bạn khác")
	args := map[string]interface{}{"child_id": w.child.ID.String()}
	rows := w.wantOK(w.call("PARENT", w.parent, "get_child_recent_learning", args))["study_sessions"].([]map[string]interface{})
	if len(rows) != 1 || rows[0]["evaluation_id"] != mine.ID {
		t.Fatalf("thiếu evaluation_id của phiếu con: %s", aiToolJSON(rows))
	}
	w.wantNoLeak(rows, theirs.ID.String())
	// Chính id đó dựng được thẻ ghi chú.
	w.wantCards(1, w.cards(w.parent, "PARENT", "add_evaluation_note", mine.ID.String(), "Cảm ơn thầy cô", args), "id lấy từ tool")
	res := w.call("PARENT", unlinked, "get_child_recent_learning", args)
	w.wantCode(res, AIToolNotLinked)
	w.wantNoLeak(res, mine.ID.String())
}

// Hai học sinh trùng tên ở hai lớp: phụ huynh của từng bạn mang đúng tên lớp của con mình, và lọc theo lớp chỉ còn phụ huynh lớp đó.
func TestAITools_Manage_MyContactsDisambiguatesSameNameChildrenByClass(t *testing.T) {
	w := newAIToolWorld(t)
	w.withManage()
	w.link(true, true)
	course := w.course(w.teacher, "Toán 9", "published", 0)
	w.class("Lớp 9A", "active", &course.ID)
	classB := w.class("Lớp 9B", "active", &course.ID)
	w.must(w.db.Where("student_id = ? AND class_id = ?", w.child.ID, classB.ID).Delete(&model.StudentClass{}).Error)
	twin := w.user("twin-student", "STUDENT")
	twinParent := w.user("twin-parent", "PARENT")
	w.must(w.db.Model(&model.User{}).Where("id IN ?", []uuid.UUID{w.child.ID, twin.ID}).Update("full_name", "Nguyễn An").Error)
	w.must(w.db.Create(&model.StudentClass{StudentID: twin.ID, ClassID: classB.ID, Status: "active"}).Error)
	rel := model.ParentStudentRelation{ParentUserID: twinParent.ID, StudentUserID: twin.ID, Status: model.ParentStudentStatusActive, CanViewProgress: true}
	w.must(w.db.Create(&rel).Error)
	classNamesOf := func(res map[string]interface{}, parent uuid.UUID) []string {
		for _, c := range res["contacts"].([]map[string]interface{}) {
			if c["user_id"] == parent {
				var names []string
				for _, k := range c["classes"].([]map[string]interface{}) {
					names = append(names, k["class_name"].(string))
				}
				return names
			}
		}
		return nil
	}
	all := w.wantOK(w.call("TEACHER", w.teacher, "get_my_contacts", map[string]interface{}{"kind": "parent", "query": "An"}))
	if a, b := classNamesOf(all, w.parent.ID), classNamesOf(all, twinParent.ID); len(a) != 1 || a[0] != "Lớp 9A" || len(b) != 1 || b[0] != "Lớp 9B" {
		t.Fatalf("mỗi phụ huynh phải mang đúng lớp của con: %s / %s (%s)", a, b, aiToolJSON(all))
	}
	onlyB := w.wantOK(w.call("TEACHER", w.teacher, "get_my_contacts", map[string]interface{}{"kind": "parent", "class_id": classB.ID.String()}))
	if len(onlyB["contacts"].([]map[string]interface{})) != 1 || classNamesOf(onlyB, twinParent.ID) == nil {
		t.Fatalf("lọc theo lớp 9B chỉ còn phụ huynh của bạn ở lớp 9B: %s", aiToolJSON(onlyB))
	}
}

func TestAIActions_StartClassNow_OnlyManagersOfActiveClasses(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp Văn 8B", "active", nil)
	outsider := w.user("t2", "TEACHER")
	start := func(actor model.User, role string, payload map[string]interface{}) []dto.AIChatAction {
		return w.cards(actor, role, "start_class_now", class.ID.String(), "", payload)
	}
	got := start(w.teacher, "TEACHER", map[string]interface{}{"duration_minutes": float64(45), "topic": "Ôn tập"})
	w.wantCards(1, got, "giảng viên của lớp")
	if got[0].Label != "Dạy ngay Lớp Văn 8B (45 phút)" || got[0].TargetID != class.ID.String() || got[0].Payload["class_id"] != class.ID.String() ||
		got[0].Payload["duration_minutes"] != 45 || got[0].Payload["topic"] != "Ôn tập" {
		t.Fatalf("thẻ Dạy ngay sai: %s", aiToolJSON(got))
	}
	if def := start(w.teacher, "TEACHER", nil); len(def) != 1 || def[0].Payload["duration_minutes"] != 60 || def[0].Label != "Dạy ngay Lớp Văn 8B (60 phút)" {
		t.Fatalf("mặc định 60 phút: %s", aiToolJSON(def))
	}
	w.wantCards(0, start(outsider, "TEACHER", nil), "giảng viên lớp khác")
	w.wantCards(0, start(w.child, "STUDENT", nil), "học sinh")
	w.wantCards(0, start(w.parent, "PARENT", nil), "phụ huynh")
	// Số trong JSON luôn là float64.
	for _, minutes := range []interface{}{float64(10), float64(29), float64(241), float64(1000), float64(-5), "một tiếng"} {
		w.wantCards(0, start(w.teacher, "TEACHER", map[string]interface{}{"duration_minutes": minutes}), "thời lượng không hợp lệ")
	}
	w.wantCards(0, w.cards(w.teacher, "TEACHER", "start_class_now", uuid.NewString(), "", nil), "lớp không tồn tại")
	w.must(w.db.Model(&class).Update("status", "draft").Error)
	w.wantCards(0, start(w.teacher, "TEACHER", nil), "lớp chưa hoạt động")
	w.must(w.db.Model(&class).Update("status", "archived").Error)
	w.wantCards(0, start(w.teacher, "TEACHER", nil), "lớp đã lưu trữ")
}
