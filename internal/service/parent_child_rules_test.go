package service

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestBuildScheduleSummary(t *testing.T) {
	sch := func(day int, start, end model.TimeOfDay) model.ClassSchedule {
		return model.ClassSchedule{DayOfWeek: day, StartTime: start, EndTime: end}
	}
	cases := []struct {
		name string
		in   []model.ClassSchedule
		want string
	}{
		{"không lịch", nil, ""},
		{"gộp cùng giờ, thứ Hai trước", []model.ClassSchedule{sch(3, "19:00", "20:30"), sch(1, "19:00", "20:30")}, "T2, T4 · 19:00–20:30"},
		{"Chủ nhật cuối tuần", []model.ClassSchedule{sch(0, "08:00", "09:00"), sch(6, "08:00", "09:00")}, "T7, CN · 08:00–09:00"},
		{"hai khung giờ", []model.ClassSchedule{sch(5, "18:00", "19:00"), sch(2, "07:00", "08:00")}, "T3 · 07:00–08:00; T6 · 18:00–19:00"},
		{"trùng ngày không lặp", []model.ClassSchedule{sch(1, "19:00", "20:00"), sch(1, "19:00", "20:00")}, "T2 · 19:00–20:00"},
	}
	for _, tc := range cases {
		if got := buildScheduleSummary(tc.in); got != tc.want {
			t.Errorf("%s: %q, muốn %q", tc.name, got, tc.want)
		}
	}
}

func TestNewInsightWindow(t *testing.T) {
	// 23:30 UTC ngày 24/11 = 06:30 ngày 25/11 giờ VN: "hôm nay" phải là 25/11 theo giờ VN.
	now := time.Date(2026, 11, 24, 23, 30, 0, 0, time.UTC)
	w, ok := newInsightWindow("week", now)
	if !ok || !w.to.Equal(ictDay(11, 26)) || !w.from.Equal(ictDay(11, 19)) || !w.prevFrom.Equal(ictDay(11, 12)) || w.buckets != 7 {
		t.Fatalf("week: %+v", w)
	}
	if _, ok := newInsightWindow("quarter", now); ok {
		t.Error("period lạ phải bị từ chối")
	}
}

func TestInsightTrendAndAverage(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	if insightTrend(f(70), f(69.5)) != "flat" || insightTrend(f(71), f(70)) != "up" || insightTrend(f(60), f(70)) != "down" || insightTrend(nil, f(1)) != "flat" {
		t.Error("trend sai")
	}
	pts := []repository.ChildGradePoint{
		{Score: decimal.NewFromInt(5), MaxScore: decimal.NewFromInt(10)},
		{Score: decimal.NewFromInt(90), MaxScore: decimal.NewFromInt(100)}, // khác thang điểm: quy về %
		{Score: decimal.NewFromInt(3), MaxScore: decimal.Zero},             // thang 0: bỏ qua
	}
	if got := averageGradePercent(pts); got == nil || *got != 70 {
		t.Errorf("average = %v, muốn 70", got)
	}
	if averageGradePercent(nil) != nil {
		t.Error("không điểm phải là nil")
	}
}

func TestBuildInsightNotes(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	notes := buildInsightNotes(insightNoteInput{avg: f(70), prevAvg: f(90), submitted: 0, overdue: 2, attendanceRate: f(50)})
	joined := strings.Join(notes, " | ")
	for _, want := range []string{"giảm 22%", "2 bài tập", "50.0%", "chưa nộp bài tập nào"} {
		if !strings.Contains(joined, want) {
			t.Errorf("thiếu %q trong %v", want, notes)
		}
	}
	// Giảm dưới 10% (82 so với 90 = -8,9%) chưa tới ngưỡng; dữ liệu tốt -> không ghi chú.
	if n := buildInsightNotes(insightNoteInput{avg: f(82), prevAvg: f(90), submitted: 3, attendanceRate: f(95)}); len(n) != 0 {
		t.Errorf("không được có ghi chú: %v", n)
	}
	if n := buildInsightNotes(insightNoteInput{avg: f(90), prevAvg: f(60), submitted: 1}); len(n) != 1 || !strings.Contains(n[0], "tăng") {
		t.Errorf("tiến bộ phải được ghi nhận: %v", n)
	}
}
