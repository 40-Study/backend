package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Luật thuần của cảnh báo học viên / chuỗi ngày học / nhắc học (không cần DB).

func TestStreakFromDays(t *testing.T) {
	today := "2026-12-04"
	cases := []struct {
		name        string
		days        []string
		cur, long   int
		activeToday bool
	}{
		{"chưa học", nil, 0, 0, false},
		{"học hôm nay 3 ngày liền", []string{"2026-12-04", "2026-12-03", "2026-12-02"}, 3, 3, true},
		{"hôm nay chưa học, chuỗi còn tới hết ngày", []string{"2026-12-03", "2026-12-02"}, 2, 2, false},
		{"nghỉ trọn 1 ngày thì mất chuỗi", []string{"2026-12-02", "2026-12-01"}, 0, 2, false},
		{"chuỗi dài nhất ở quá khứ", []string{"2026-12-04", "2026-11-20", "2026-11-19", "2026-11-18", "2026-11-17"}, 1, 4, true},
	}
	for _, c := range cases {
		st := streakFromDays(c.days, today)
		if st.current != c.cur || st.longest != c.long || st.activeToday != c.activeToday {
			t.Errorf("%s: %+v", c.name, st)
		}
	}
}

func TestReminderStageAndStudentNotice(t *testing.T) {
	if reminderStageFor(0) != reminderStageNone || reminderStageFor(1) != reminderStageGentle || reminderStageFor(2) != reminderStageGentle ||
		reminderStageFor(3) != reminderStageStrong {
		t.Fatal("mức nhắc theo ngày nghỉ sai")
	}
	if _, _, _, ok := inactivityStudentNotice(0, 5); ok {
		t.Fatal("hôm nay đã học: không nhắc")
	}
	if k, title, _, ok := inactivityStudentNotice(1, 5); !ok || k != model.InactivityNoticeStudentGentle || title != "Chuỗi 5 ngày học sắp mất!" {
		t.Fatalf("ngày 1: %s %s", k, title)
	}
	if k, _, _, _ := inactivityStudentNotice(2, 0); k != model.InactivityNoticeStudentGentle {
		t.Fatal("ngày 2 phải nhẹ")
	}
	if k, _, _, _ := inactivityStudentNotice(3, 0); k != model.InactivityNoticeStudentStrong {
		t.Fatal("ngày 3 phải mạnh")
	}
	if _, _, _, ok := inactivityStudentNotice(inactivityStudentMaxDays+1, 0); ok {
		t.Fatal("quá trần ngày thì thôi nhắc")
	}
}

func TestAlertLevelForCount(t *testing.T) {
	if alertLevelForCount(0) != "none" || alertLevelForCount(1) != "medium" || alertLevelForCount(2) != "high" || alertLevelForCount(5) != "high" {
		t.Fatal("mức cảnh báo: >=2 high, 1 medium, 0 none")
	}
}

func TestEvalAbsentStreak(t *testing.T) {
	s1, s2, s3 := uuid.New(), uuid.New(), uuid.New()
	rows := []attendanceSignalRow{{s1, "2026-12-03", "absent"}, {uuid.New(), "2026-12-02", "excused"}, {s2, "2026-12-01", "absent"}, {s3, "2026-11-30", "present"}}
	e := evalAbsentStreak(rows, 2, true)
	if !e.active || e.recovered || e.key != "absent:2026-12-01:"+s2.String() || e.meta["consecutive_absences"] != 2 {
		t.Fatalf("có phép không phá chuỗi vắng: %+v", e)
	}
	if e := evalAbsentStreak(rows, 3, true); e.active {
		t.Fatal("ngưỡng 3 chưa đạt")
	}
	ok := evalAbsentStreak([]attendanceSignalRow{{s1, "2026-12-03", "present"}, {s2, "2026-12-02", "late"}, {s3, "2026-12-01", "absent"}}, 2, true)
	if ok.active || !ok.recovered {
		t.Fatalf("2 buổi có mặt/đi muộn liên tiếp phải tự đóng: %+v", ok)
	}
	half := evalAbsentStreak([]attendanceSignalRow{{s1, "2026-12-03", "present"}, {s2, "2026-12-02", "absent"}}, 2, true)
	if half.active || half.recovered {
		t.Fatalf("1 buổi có mặt chưa đủ tự đóng: %+v", half)
	}
}

func TestEvalMissedAssignments(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	now := time.Now()
	rows := []assignmentSignalRow{{a, "B3", now, false}, {b, "B2", now, false}, {c, "B1", now, true}}
	e := evalMissedAssignments(rows, 2, true)
	if !e.active || e.key != "missed:"+b.String() {
		t.Fatalf("%+v", e)
	}
	r := evalMissedAssignments([]assignmentSignalRow{{a, "B3", now, true}, {b, "B2", now, true}}, 2, true)
	if r.active || !r.recovered {
		t.Fatal("nộp 2 bài liên tiếp phải tự đóng")
	}
}

func TestEvalScoreDrop(t *testing.T) {
	mk := func(scores ...float64) []scoreSignalRow {
		out := []scoreSignalRow{}
		for _, s := range scores {
			out = append(out, scoreSignalRow{AssignmentID: uuid.New(), Title: "B", Score: s})
		}
		return out
	}
	// gần nhất 60,60,60 (TB 60), trước đó 80,80,80 (TB 80) -> giảm 25%.
	e := evalScoreDrop(mk(60, 60, 60, 80, 80, 80), 3, 20, true)
	if !e.active || e.meta["drop_percent"] != 25.0 || e.meta["previous_avg"] != 80.0 {
		t.Fatalf("%+v", e)
	}
	// đúng biên 20%: 64 vs 80.
	if e := evalScoreDrop(mk(64, 64, 64, 80, 80, 80), 3, 20, true); !e.active {
		t.Fatal("giảm đúng 20% phải cảnh báo")
	}
	if e := evalScoreDrop(mk(65, 65, 65, 80, 80, 80), 3, 20, true); e.active {
		t.Fatal("giảm 18.75% chưa tới ngưỡng")
	}
	if e := evalScoreDrop(mk(10, 10, 10, 10, 10), 3, 20, true); e.active {
		t.Fatal("chưa đủ 2W bài thì không cảnh báo")
	}
	if e := evalScoreDrop(mk(0, 0, 0, 0, 0, 0), 3, 20, true); e.active {
		t.Fatal("TB trước = 0 thì không tính được mức giảm, không cảnh báo")
	}
	if e := evalScoreDrop(mk(0, 0, 0, 0, 0, 0), 3, 5, true); e.active {
		t.Fatal("TB trước = 0 với ngưỡng thấp vẫn không cảnh báo")
	}
	meta, _ := json.Marshal(map[string]any{"previous_avg": 80.0})
	if !evalScoreDrop(mk(80, 85, 75), 3, 20, true).isRecovered(meta) {
		t.Fatal("TB gần nhất về lại mức trước (80) phải tự đóng")
	}
	if evalScoreDrop(mk(70, 85, 75), 3, 20, true).isRecovered(meta) {
		t.Fatal("TB 76.7 < 80 chưa tự đóng")
	}
}

func TestEvalInactiveAINoParent(t *testing.T) {
	today := "2026-12-04"
	if e := evalInactive("2026-11-27", today, 0, 7, true); !e.active || e.key != "inactive:2026-11-27" {
		t.Fatalf("nghỉ 7 ngày: %+v", e)
	}
	if e := evalInactive("2026-11-28", today, 0, 7, true); e.active {
		t.Fatal("nghỉ 6 ngày chưa cảnh báo")
	}
	if e := evalInactive("2026-12-04", today, 2, 7, true); !e.recovered {
		t.Fatal("học lại 2 ngày liên tiếp phải tự đóng")
	}
	if e := evalInactive("2026-12-04", today, 1, 7, true); e.recovered {
		t.Fatal("học lại 1 ngày chưa tự đóng")
	}
	id := uuid.New()
	if e := evalAINeedsAttention(&evaluationSignalRow{ID: id, PerformanceBand: "needs_attention", OverallScore: 40}, true); !e.active || e.key != "ai:"+id.String() {
		t.Fatalf("%+v", e)
	}
	if e := evalAINeedsAttention(&evaluationSignalRow{ID: id, PerformanceBand: "good"}, true); e.active || !e.recovered {
		t.Fatal("band khác needs_attention phải tự đóng")
	}
	if e := evalNoParent(false, today, true); !e.active {
		t.Fatal("không phụ huynh phải cảnh báo")
	}
	if e := evalNoParent(true, today, true); e.active || !e.recovered {
		t.Fatal("có phụ huynh phải tự đóng")
	}
}

func TestResolveAlertThresholdsPrecedence(t *testing.T) {
	i := func(v int) *int { return &v }
	b := func(v bool) *bool { return &v }
	teacher := &model.StudentAlertThreshold{AbsentConsecutive: i(3), InactiveDays: i(10), NoParentEnabled: b(false)}
	class := &model.StudentAlertThreshold{AbsentConsecutive: i(4)}
	student := &model.StudentAlertThreshold{AbsentConsecutive: i(5), NoParentEnabled: b(true)}
	eff, src := resolveAlertThresholds(thresholdLayer{"teacher", teacher}, thresholdLayer{"class", class}, thresholdLayer{"student", student})
	if eff.AbsentConsecutive != 5 || src["absent_consecutive"] != "student" || eff.InactiveDays != 10 || src["inactive_days"] != "teacher" ||
		!eff.NoParentEnabled || src["no_parent_enabled"] != "student" || eff.MissedConsecutive != 2 || src["missed_consecutive"] != "default" {
		t.Fatalf("học viên > lớp > giảng viên > mặc định: %+v %v", eff, src)
	}
	eff, _ = resolveAlertThresholds(thresholdLayer{"teacher", teacher}, thresholdLayer{"class", class}, thresholdLayer{"student", nil})
	if eff.AbsentConsecutive != 4 || eff.NoParentEnabled {
		t.Fatalf("không có cấp học viên thì lấy lớp: %+v", eff)
	}
}

func TestValidateAlertThresholds(t *testing.T) {
	bad := 0
	if err := validateAlertThresholds(dtoThreshold(func(v *thresholdValues) { v.AbsentConsecutive = &bad })); err == nil {
		t.Fatal("absent_consecutive = 0 phải lỗi")
	}
	big := 101
	wantKnown(t, validateAlertThresholds(dtoThreshold(func(v *thresholdValues) { v.ScoreDropPercent = &big })), 400, InvalidAlertThresholdCode)
	ok := 7
	if err := validateAlertThresholds(dtoThreshold(func(v *thresholdValues) { v.InactiveDays = &ok })); err != nil {
		t.Fatal(err)
	}
}

type thresholdValues = dto.AlertThresholdValuesDTO

func dtoThreshold(set func(v *thresholdValues)) thresholdValues {
	var v thresholdValues
	set(&v)
	return v
}

func TestActiveUnderStoredThreshold(t *testing.T) {
	today := "2026-12-04"
	th := defaultAlertThresholds
	th.InactiveDays = 10
	in := studentSignalInput{lastActive: "2026-11-26"} // nghỉ 8 ngày
	meta, _ := json.Marshal(map[string]any{"threshold_days": 7})
	if !activeUnderStoredThreshold(model.StudentAlertSignalInactive, in, th, today, meta) {
		t.Fatal("đúng theo ngưỡng cũ 7, sai theo ngưỡng mới 10 -> ngưỡng đã đổi")
	}
	same, _ := json.Marshal(map[string]any{"threshold_days": 10})
	if activeUnderStoredThreshold(model.StudentAlertSignalInactive, in, th, today, same) {
		t.Fatal("ngưỡng không đổi thì không phải threshold_changed")
	}
	s1, s2 := uuid.New(), uuid.New()
	// Vắng 2 rồi có mặt 1 buổi: lưng chừng tự nhiên, ngưỡng không đổi -> không đóng vì đổi ngưỡng.
	inAbs := studentSignalInput{attendance: []attendanceSignalRow{{s1, "2026-12-03", "present"}, {s2, "2026-12-02", "absent"}}}
	m2, _ := json.Marshal(map[string]any{"threshold": 2})
	if activeUnderStoredThreshold(model.StudentAlertSignalAbsentStreak, inAbs, defaultAlertThresholds, today, m2) {
		t.Fatal("lưng chừng tự nhiên không phải đổi ngưỡng")
	}
	if activeUnderStoredThreshold(model.StudentAlertSignalNoParent, in, th, today, meta) {
		t.Fatal("tín hiệu không có ngưỡng số luôn false")
	}
}

func TestAlertBaselineAndSameJSON(t *testing.T) {
	stored := json.RawMessage(`{"previous_avg": 80, "recent_avg": 60}`)
	out, err := keepAlertBaseline(model.StudentAlertSignalScoreDrop, stored, []byte(`{"previous_avg":70,"recent_avg":55}`))
	if err != nil || !sameJSON(json.RawMessage(out), []byte(`{"recent_avg":55,"previous_avg":80}`)) {
		t.Fatalf("giữ previous_avg lúc phát hiện: %s %v", out, err)
	}
	if out, _ := keepAlertBaseline(model.StudentAlertSignalInactive, stored, []byte(`{"a":1}`)); string(out) != `{"a":1}` {
		t.Fatal("tín hiệu khác giữ nguyên metadata mới")
	}
	if sameJSON(json.RawMessage(`{"a": 1}`), []byte(`{"a":2}`)) || !sameJSON(json.RawMessage(`{"b": 2, "a": 1}`), []byte(`{"a":1,"b":2}`)) {
		t.Fatal("sameJSON so giá trị, không so chuỗi")
	}
}
