package service

import (
	"testing"

	"study.com/v1/internal/model"
)

// Giảng viên chỉ xem được tình hình lớp mình phụ trách; class_id của lớp khác bị từ chối và không kèm dữ liệu.
func TestAITools_ClassInsights_OnlyForTeacherOfTheClass(t *testing.T) {
	w := newAIToolWorld(t)
	class := w.class("Lớp Toán 8A", "active", nil)
	w.grade(class, nil, 3, 10, parentChildNow)
	w.session(class, 1, ictDay(11, 18), model.AttendanceAbsent)
	w.session(class, 2, ictDay(11, 20), model.AttendanceAbsent)
	args := map[string]interface{}{"class_id": class.ID.String()}

	outsider := w.user("t2", "TEACHER")
	denied := w.call("TEACHER", outsider, "get_class_insights", args)
	w.wantCode(denied, AIToolPermissionDenied)
	w.wantNoLeak(denied, "Lớp Toán 8A")
	if classes := w.wantOK(w.call("TEACHER", outsider, "get_my_classes", nil))["classes"].([]map[string]interface{}); len(classes) != 0 {
		t.Fatalf("giảng viên khác không được thấy lớp này, nhận %s", aiToolJSON(classes))
	}

	mine := w.wantOK(w.call("TEACHER", w.teacher, "get_my_classes", nil))["classes"].([]map[string]interface{})
	if len(mine) != 1 || mine[0]["class_id"] != class.ID {
		t.Fatalf("giảng viên phải thấy lớp mình dạy, nhận %s", aiToolJSON(mine))
	}
	out := w.wantOK(w.call("TEACHER", w.teacher, "get_class_insights", args))
	grades := out["grades"].(map[string]interface{})
	attendance := out["attendance"].(map[string]interface{})
	attention := out["students_needing_attention"].([]map[string]interface{})
	if out["student_count"] != int64(1) || grades["class_average_percentage"] != 30.0 || attendance["absent"] != 2 || len(attention) != 1 {
		t.Fatalf("tình hình lớp sai: %s", aiToolJSON(out))
	}
	if reasons := attention[0]["reasons"].([]string); len(reasons) != 2 {
		t.Fatalf("học viên điểm thấp và vắng 2 buổi phải có 2 lý do, nhận %v", reasons)
	}
	w.wantNoLeak(out, w.child.Email, "40study.test")
}
