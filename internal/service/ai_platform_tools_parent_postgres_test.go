package service

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"study.com/v1/internal/model"
)

// Phụ huynh chưa liên kết (hoặc liên kết chưa active) không lấy được gì về học sinh, dù gửi đúng child_id.
func TestAITools_Parent_NotLinkedIsRejectedByEveryChildTool(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp Toán", "active", nil)
	w.grade(class, nil, 9, 10, parentChildNow)
	args := map[string]interface{}{"child_id": w.child.ID.String()}
	childTools := []string{"get_child_overview", "get_child_schedule", "get_child_recent_learning", "get_child_grades",
		"get_child_attendance", "get_child_assignments"}
	for _, tool := range childTools {
		w.wantCode(w.call("PARENT", w.parent, tool, args), AIToolNotLinked)
	}
	// Liên kết đang chờ xác nhận vẫn là chưa liên kết.
	w.must(w.db.Create(&model.ParentStudentRelation{ParentUserID: w.parent.ID, StudentUserID: w.child.ID, Status: "pending"}).Error)
	for _, tool := range childTools {
		w.wantCode(w.call("PARENT", w.parent, tool, args), AIToolNotLinked)
	}
	if children := w.wantOK(w.call("PARENT", w.parent, "list_my_children", nil))["children"].([]map[string]interface{}); len(children) != 0 {
		t.Fatalf("liên kết pending không được liệt kê, nhận %v", children)
	}
	w.wantCode(w.call("PARENT", w.parent, "search_courses", map[string]interface{}{"for_child_id": w.child.ID.String()}), AIToolNotLinked)
	w.wantCode(w.call("PARENT", w.parent, "get_child_grades", map[string]interface{}{"child_id": "khong-phai-uuid"}), AIToolInvalidArgs)
}

// can_view_grades=false: tool điểm bị từ chối, tool bài tập vẫn trả tiến độ nhưng không có điểm hay kết quả chấm.
func TestAITools_Parent_GradePermissionGatesGradesAndHidesAssignmentScores(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(false, true)
	class := w.class("Lớp Python", "active", nil)
	due := parentChildNow.Add(48 * time.Hour)
	done := w.assignment(class, "Bài vòng lặp", &due, true)
	w.assignment(class, "Bài hàm", &due, true)
	w.submit(done, model.VerdictAccepted, parentChildNow.Add(-time.Hour))
	w.grade(class, &done, 9, 10, parentChildNow)
	args := map[string]interface{}{"child_id": w.child.ID.String(), "status": "all"}

	w.wantCode(w.call("PARENT", w.parent, "get_child_grades", args), AIToolPermissionDenied)

	hidden := w.wantOK(w.call("PARENT", w.parent, "get_child_assignments", args))
	rows := hidden["assignments"].([]map[string]interface{})
	if hidden["scores_hidden"] != true || len(rows) != 2 {
		t.Fatalf("thiếu quyền xem điểm: phải có cờ scores_hidden và đủ 2 bài, nhận %s", aiToolJSON(hidden))
	}
	// Ghi chú nói rõ CON là người cấp quyền, ở Cài đặt › Gia đình, và điểm đang ẩn chứ không phải chưa chấm.
	hiddenNote, _ := hidden["ghi_chu"].(string)
	for _, want := range []string{"chưa được con cấp quyền xem điểm số", "điểm đang được ẩn", "do chính con bật", "Cài đặt › Gia đình", "không phải do giảng viên hay nhà trường"} {
		if !strings.Contains(hiddenNote, want) {
			t.Fatalf("ghi_chu thiếu %q: %q", want, hiddenNote)
		}
	}
	// Tool bị từ chối hẳn (get_child_grades) cũng chỉ đúng nơi mở quyền.
	if denied := w.call("PARENT", w.parent, "get_child_grades", args); denied.Error == nil || !strings.Contains(denied.Error.Message, "Cài đặt › Gia đình") ||
		len([]rune(denied.Error.Message)) > 300 {
		t.Fatalf("lỗi thiếu quyền phải kèm cách mở quyền và gọn dưới 300 ký tự, nhận %+v", denied.Error)
	}
	for _, r := range rows {
		for _, key := range []string{"best_score", "best_verdict", "test_cases_passed", "total_test_cases"} {
			if _, ok := r[key]; ok {
				t.Fatalf("không được trả %s khi thiếu quyền xem điểm: %s", key, aiToolJSON(r))
			}
		}
		if r["status"] == "graded" {
			t.Fatalf("trạng thái đã đạt là kết quả chấm, phải ẩn: %s", aiToolJSON(r))
		}
		// Bài đã nộp có thể đã được chấm: nhãn phải nói điểm đang ẩn, không được nói chưa chấm / chưa có điểm.
		label, _ := r["status_label"].(string)
		if r["status"] == "submitted" && (!strings.Contains(label, "đang được ẩn") || strings.Contains(label, "chưa có điểm") || strings.Contains(label, "chờ")) {
			t.Fatalf("thiếu quyền xem điểm thì bài đã nộp phải ghi điểm đang ẩn, nhận nhãn %q", label)
		}
	}
	w.wantNoLeak(hidden, "CHILD_CODE_SECRET", "STARTER_SECRET", "accepted")

	children := w.wantOK(w.call("PARENT", w.parent, "list_my_children", nil))["children"].([]map[string]interface{})
	if len(children) != 1 || children[0]["permissions"].(map[string]bool)["grades"] {
		t.Fatalf("list_my_children phải báo quyền grades=false, nhận %s", aiToolJSON(children))
	}
	w.wantNoLeak(children, w.child.Email, "40study.test")

	// Bật quyền xem điểm: cùng lời gọi trả điểm.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_grades", true).Error)
	grades := w.wantOK(w.call("PARENT", w.parent, "get_child_grades", args))
	if grades["total"] != 1 {
		t.Fatalf("có quyền xem điểm phải thấy 1 dòng điểm, nhận %s", aiToolJSON(grades))
	}
	shown := w.wantOK(w.call("PARENT", w.parent, "get_child_assignments", map[string]interface{}{"child_id": w.child.ID.String(), "status": "graded"}))
	graded := shown["assignments"].([]map[string]interface{})
	if _, hiddenFlag := shown["scores_hidden"]; hiddenFlag || len(graded) != 1 || graded[0]["best_verdict"] != "accepted" {
		t.Fatalf("có quyền xem điểm phải thấy bài đã đạt kèm kết quả, nhận %s", aiToolJSON(shown))
	}
}

// can_view_attendance=false chặn chuyên cần; phụ huynh khác không đọc được con của người khác.
func TestAITools_Parent_AttendancePermissionAndOtherParents(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, false)
	class := w.class("Lớp Văn", "active", nil)
	w.session(class, 1, ictDay(11, 20), model.AttendanceAbsent)
	args := map[string]interface{}{"child_id": w.child.ID.String()}

	w.wantCode(w.call("PARENT", w.parent, "get_child_attendance", args), AIToolPermissionDenied)
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_attendance", true).Error)
	att := w.wantOK(w.call("PARENT", w.parent, "get_child_attendance", args))
	if records := att["recent_records"].([]map[string]interface{}); len(records) != 1 || records[0]["status"] != "absent" {
		t.Fatalf("có quyền xem chuyên cần phải thấy buổi vắng, nhận %s", aiToolJSON(att))
	}

	stranger := w.user("p2", "PARENT")
	for _, tool := range []string{"get_child_overview", "get_child_attendance", "get_child_grades"} {
		w.wantCode(w.call("PARENT", stranger, tool, args), AIToolNotLinked)
	}
	// can_view_progress=false chặn buổi học gần đây và bài tập.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_progress", false).Error)
	w.wantCode(w.call("PARENT", w.parent, "get_child_recent_learning", args), AIToolPermissionDenied)
	w.wantCode(w.call("PARENT", w.parent, "get_child_assignments", args), AIToolPermissionDenied)
}

// Mỗi tool chỉ chạy với vai trò trong bảng hợp đồng; vai trò lấy từ actor token, không từ tham số.
func TestAITools_RoleTableIsEnforced(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(true, true)
	child := map[string]interface{}{"child_id": w.child.ID.String()}
	denied := []struct {
		role string
		user model.User
		tool string
		args map[string]interface{}
	}{
		{"STUDENT", w.parent, "get_child_grades", child},
		{"TEACHER", w.parent, "list_my_children", nil},
		{"PARENT", w.child, "get_my_grades", nil},
		{"PARENT", w.child, "get_my_schedule", nil},
		{"STUDENT", w.teacher, "get_my_classes", nil},
		{"ADMIN", w.teacher, "get_class_insights", map[string]interface{}{"class_id": w.child.ID.String()}},
		{"PARENT", w.parent, "get_lesson_content", map[string]interface{}{"lesson_id": w.child.ID.String()}},
	}
	for _, d := range denied {
		w.wantCode(w.call(d.role, d.user, d.tool, d.args), AIToolPermissionDenied)
	}
	// Tham số tự xưng vai trò/người dùng bị bỏ qua: học viên vẫn chỉ thấy điểm của chính mình.
	class := w.class("Lớp Lý", "active", nil)
	w.grade(class, nil, 7, 10, parentChildNow)
	mine := w.wantOK(w.call("STUDENT", w.other, "get_my_grades", map[string]interface{}{"student_id": w.child.ID.String(), "role": "ADMIN"}))
	if mine["total"] != 0 {
		t.Fatalf("học viên khác không được thấy điểm của người khác, nhận %s", aiToolJSON(mine))
	}
	if own := w.wantOK(w.call("STUDENT", w.child, "get_my_grades", nil)); own["total"] != 1 {
		t.Fatalf("học viên phải thấy điểm của mình, nhận %s", aiToolJSON(own))
	}
	if res := w.tools.Call(w.ctx, AIActor{UserID: w.child.ID, Role: "STUDENT"}, "drop_tables", nil); res.OK || res.Error.Code != AIToolNotFound {
		t.Fatalf("tool lạ phải not_found, nhận %+v", res)
	}
}

// Buổi học gần đây của con: thiếu can_view_grades thì không có con số chấm điểm hay xếp loại nào; thiếu
// can_view_attendance thì buổi học trực tuyến (thông tin con có mặt) không xuất hiện.
func TestAITools_ChildRecentLearning_HidesScoresAndLivePresenceByLinkFlags(t *testing.T) {
	w := newAIToolWorld(t)
	w.link(false, false)
	w.must(w.db.AutoMigrate(&model.SessionEvaluation{}))
	score := func(v int) *int { return &v }
	ended := parentChildNow.Add(-24 * time.Hour)
	for _, e := range []model.SessionEvaluation{
		{SourceType: model.SessionEvalSourceVideo, SessionTitle: "Video đệ quy", OverallScore: 91, PerformanceBand: "excellent", RiskLevel: "low",
			FocusScore: score(93), EngagementScore: score(94), ComprehensionScore: score(95)},
		{SourceType: model.SessionEvalSourceLive, SessionTitle: "Buổi trực tuyến tối thứ ba", OverallScore: 37, PerformanceBand: "needs_attention",
			RiskLevel: "high", FocusScore: score(38)},
	} {
		e.StudentID, e.SourceSessionID = w.child.ID, uuid.New()
		e.SessionStartedAt, e.SessionEndedAt, e.DurationSeconds, e.ActiveSeconds = ended.Add(-time.Hour), ended, 3600, 3000
		e.MetricsJSON, e.TimelineJSON, e.AIAnalysisJSON = datatypes.JSON("{}"), datatypes.JSON("[]"), datatypes.JSON("{}")
		w.must(w.db.Create(&e).Error)
	}
	args := map[string]interface{}{"child_id": w.child.ID.String()}
	setFlags := func(grades, attendance bool) {
		w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).
			Updates(map[string]interface{}{"can_view_grades": grades, "can_view_attendance": attendance}).Error)
	}
	scoreKeys := []string{"overall_score", "performance_band", "risk_level", "focus_score", "engagement_score", "comprehension_score"}
	sessions := func() (map[string]interface{}, []map[string]interface{}) {
		out := w.wantOK(w.call("PARENT", w.parent, "get_child_recent_learning", args))
		return out, out["study_sessions"].([]map[string]interface{})
	}

	// Không quyền điểm, không quyền chuyên cần: chỉ còn buổi video, không có điểm.
	out, rows := sessions()
	if len(rows) != 1 || rows[0]["kind"] != model.SessionEvalSourceVideo || out["scores_hidden"] != true || out["live_sessions_hidden"] != true {
		t.Fatalf("thiếu cả hai quyền: chỉ được thấy buổi video và cờ ẩn, nhận %s", aiToolJSON(out))
	}
	// Lời giải thích cho phụ huynh là câu tiếng Việt trong ghi_chu, không chứa tên trường nội bộ.
	note, _ := out["ghi_chu"].(string)
	if !strings.Contains(note, "chưa được con cấp quyền xem điểm số") || !strings.Contains(note, "chưa được con cấp quyền xem chuyên cần") ||
		!strings.Contains(note, "do chính con bật") || strings.Count(note, "Cài đặt › Gia đình") != 1 ||
		strings.Contains(note, "hidden") || strings.Contains(note, "_") {
		t.Fatalf("ghi_chu phải là câu tiếng Việt cho cả hai quyền còn thiếu, chỉ đúng một lần nơi mở quyền, nhận %q", note)
	}
	if _, has := rows[0]["scores_hidden"]; has {
		t.Fatalf("từng buổi học không mang cờ nội bộ: %s", aiToolJSON(rows[0]))
	}
	w.wantNoLeak(out, "Buổi trực tuyến tối thứ ba", "excellent", "needs_attention")
	for _, key := range scoreKeys {
		if _, has := rows[0][key]; has {
			t.Fatalf("thiếu can_view_grades mà vẫn có %s: %s", key, aiToolJSON(rows[0]))
		}
	}

	// Có quyền chuyên cần, vẫn không quyền điểm: thấy buổi trực tuyến nhưng không có điểm.
	setFlags(false, true)
	out, rows = sessions()
	if len(rows) != 2 || out["live_sessions_hidden"] != nil || out["scores_hidden"] != true {
		t.Fatalf("có can_view_attendance phải thấy cả buổi trực tuyến, nhận %s", aiToolJSON(out))
	}
	for _, row := range rows {
		for _, key := range scoreKeys {
			if _, has := row[key]; has {
				t.Fatalf("thiếu can_view_grades mà vẫn có %s: %s", key, aiToolJSON(row))
			}
		}
	}
	w.wantNoLeak(out, "excellent", "needs_attention")

	// Có quyền điểm, không quyền chuyên cần: buổi video có điểm, buổi trực tuyến vẫn ẩn.
	setFlags(true, false)
	out, rows = sessions()
	if len(rows) != 1 || rows[0]["overall_score"] != 91 || rows[0]["performance_band"] != "excellent" || out["scores_hidden"] != nil {
		t.Fatalf("có can_view_grades phải thấy điểm của buổi video, nhận %s", aiToolJSON(out))
	}
	w.wantNoLeak(out, "Buổi trực tuyến tối thứ ba")

	// Đủ hai quyền: thấy hết.
	setFlags(true, true)
	if out, rows = sessions(); len(rows) != 2 || out["ghi_chu"] != nil {
		t.Fatalf("đủ quyền phải thấy cả hai buổi và không có ghi chú thiếu quyền, nhận %s", aiToolJSON(out))
	}
}
