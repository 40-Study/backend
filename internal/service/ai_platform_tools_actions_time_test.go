package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAIParseActionTime_OffsetOrVietnamLocal(t *testing.T) {
	for raw, want := range map[string]string{
		"2026-11-26T19:00:00+07:00": "2026-11-26 19:00",
		"2026-11-26T12:00:00Z":      "2026-11-26 19:00", // UTC đổi sang giờ Việt Nam
		"2026-11-26T19:00:00":       "2026-11-26 19:00",
		"2026-11-26T19:00":          "2026-11-26 19:00",
		"2026-11-26 19:00":          "2026-11-26 19:00",
	} {
		got, ok := aiParseActionTime(raw)
		if !ok || got.Format("2006-01-02 15:04") != want || got.Location() != vnZone {
			t.Errorf("%q: nhận %v ok=%v, muốn %s giờ Việt Nam", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "mai", "2026-11-26", "19:00", "26/11/2026 19:00"} {
		if _, ok := aiParseActionTime(raw); ok {
			t.Errorf("%q không phải ISO-8601 nên phải bị từ chối", raw)
		}
	}
}

func TestAISessionWindow_FutureSameDayAtMostTwelveHours(t *testing.T) {
	s := &AIPlatformToolService{now: func() time.Time { return time.Date(2026, 11, 25, 10, 0, 0, 0, vnZone) }}
	cases := []struct {
		start, end string
		ok         bool
	}{
		{"2026-11-26T19:00:00+07:00", "2026-11-26T20:30:00+07:00", true},
		{"2026-11-26T08:00:00+07:00", "2026-11-26T20:00:00+07:00", true},  // đúng 12 giờ
		{"2026-11-26T07:59:00+07:00", "2026-11-26T20:00:00+07:00", false}, // hơn 12 giờ
		{"2026-11-26T19:00:00+07:00", "2026-11-26T19:00:00+07:00", false}, // end = start
		{"2026-11-26T19:00:00+07:00", "2026-11-26T18:00:00+07:00", false}, // end trước start
		{"2026-11-25T09:00:00+07:00", "2026-11-25T11:00:00+07:00", false}, // đã bắt đầu
		{"2026-11-26T23:00:00+07:00", "2026-11-27T01:00:00+07:00", false}, // qua ngày
	}
	for _, c := range cases {
		_, _, ok := s.aiSessionWindow(aiToolArgs{"start_at": c.start, "end_at": c.end})
		if ok != c.ok {
			t.Errorf("%s -> %s: muốn ok=%v, nhận %v", c.start, c.end, c.ok, ok)
		}
	}
}

func TestAIActionPayload_NestedOrFlat(t *testing.T) {
	nested := aiActionPayload(map[string]interface{}{"kind": "k", "payload": map[string]interface{}{"a": "1"}, "b": "2"})
	if nested.str("a") != "1" || nested.str("b") != "" {
		t.Errorf("payload lồng phải lấy đúng đối tượng payload, nhận %v", nested)
	}
	flat := aiActionPayload(map[string]interface{}{"kind": "k", "target_id": "t", "text": "x", "start_at": "s"})
	if flat.str("start_at") != "s" || flat.str("kind") != "" || flat.str("target_id") != "" || flat.str("text") != "" {
		t.Errorf("payload phẳng phải bỏ kind/target_id/text, nhận %v", flat)
	}
}

// Thẻ không phải của vai (hoặc không có service phía sau) bị bỏ, không panic; tối đa aiChatMaxActions thẻ.
func TestValidateActions_NewKindsWithoutServicesAreDropped(t *testing.T) {
	s := NewAIPlatformToolService(AIPlatformToolDeps{})
	id := uuid.NewString()
	var items []interface{}
	for _, kind := range []string{"message_parent", "create_class_session", "reschedule_class_session", "cancel_class_session", "start_class_now",
		"extend_assignment_deadline", "create_leave_request", "add_evaluation_note", "open_tuition", "nope"} {
		items = append(items, map[string]interface{}{"kind": kind, "target_id": id, "text": "x", "payload": map[string]interface{}{
			"start_at": "2099-01-01T10:00:00+07:00", "end_at": "2099-01-01T11:00:00+07:00", "due_at": "2099-01-02T10:00:00+07:00", "reason": "r", "child_id": id}})
	}
	for _, role := range []string{"TEACHER", "PARENT", "STUDENT", "ADMIN"} {
		if got := s.ValidateActions(context.Background(), AIActor{UserID: uuid.New(), Role: role}, map[string]interface{}{"actions": items}); len(got) != 0 {
			t.Errorf("%s: không có service thì không thẻ nào hợp lệ, nhận %v", role, got)
		}
	}
}

func TestAIClassLabel_DoesNotDoubleTheWordLop(t *testing.T) {
	for in, want := range map[string]string{
		"Lớp ReactJS K12": "Lớp ReactJS K12",
		"  lớp Toán 9A  ": "lớp Toán 9A",
		"LỚP Lý 8":        "LỚP Lý 8",
		"ReactJS K12":     "lớp ReactJS K12",
		"Lớpmột":          "lớp Lớpmột", // không phải từ "Lớp" đứng riêng
		"":                "lớp ",
	} {
		if got := aiClassLabel(in); got != want {
			t.Errorf("aiClassLabel(%q) = %q, muốn %q", in, got, want)
		}
	}
}
