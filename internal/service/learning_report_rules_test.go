package service

import (
	"strings"
	"testing"

	"study.com/v1/internal/model"
)

func f64(v float64) *float64 { return &v }
func intp(v int) *int        { return &v }

func baseReportInput() childReportInput {
	return childReportInput{periodLabel: "7 ngày gần nhất", days: 7, attendanceAllowed: true, attendanceRate: f64(100),
		avgScore: f64(80), prevAvgScore: f64(80), focusAvg: f64(80), prevFocusAvg: f64(82), studyMinutes: 105,
		labelCounts: map[string]int{model.LearningLabelEffective: 3, model.LearningLabelDistracted: 1}, inactiveDays: intp(0)}
}

func TestReport_NoSignalsIsLowRisk(t *testing.T) {
	r := buildChildReport(baseReportInput())
	if r.RiskLevel != RiskLow || r.Source != LearningSourceRuleBased {
		t.Fatalf("muốn low/rule_based, nhận %s/%s", r.RiskLevel, r.Source)
	}
	if r.ProgressVsGoal.Value == nil || *r.ProgressVsGoal.Value != 50 { // 105 / (30 × 7) = 50%
		t.Errorf("progress_vs_goal: %+v", r.ProgressVsGoal)
	}
	if r.Attitude.Value == nil || *r.Attitude.Value != 75 {
		t.Errorf("attitude = %% phiên effective, muốn 75: %+v", r.Attitude)
	}
	if !strings.Contains(r.Summary, "thấp") || !strings.Contains(r.Summary, "105 phút") {
		t.Errorf("summary: %s", r.Summary)
	}
}

// Không học 3 ngày + focus giảm 15 điểm + quá hạn tăng -> 3 tín hiệu -> high, lý do nằm trong summary.
func TestReport_InactiveFocusDropOverdueIsHigh(t *testing.T) {
	in := baseReportInput()
	in.inactiveDays, in.focusAvg, in.prevFocusAvg, in.overdue, in.prevOverdue = intp(3), f64(60), f64(75), 2, 0
	r := buildChildReport(in)
	if r.RiskLevel != RiskHigh {
		t.Fatalf("muốn high, nhận %s", r.RiskLevel)
	}
	for _, want := range []string{"không học 3 ngày", "điểm tập trung giảm", "bài quá hạn tăng"} {
		if !strings.Contains(r.Summary, want) {
			t.Errorf("summary thiếu %q: %s", want, r.Summary)
		}
	}
}

func TestReport_OneSignalIsMedium_SevereInactivityIsHigh(t *testing.T) {
	in := baseReportInput()
	in.attendanceRate = f64(70)
	if r := buildChildReport(in); r.RiskLevel != RiskMedium || !strings.Contains(r.Attendance.Text, "Dưới mức 80%") {
		t.Fatalf("chuyên cần 70%% muốn medium + cảnh báo, nhận %s / %s", r.RiskLevel, r.Attendance.Text)
	}
	in = baseReportInput()
	in.inactiveDays = intp(7)
	if r := buildChildReport(in); r.RiskLevel != RiskHigh {
		t.Fatalf("không học 7 ngày muốn high, nhận %s", r.RiskLevel)
	}
}

func TestReport_MissingDataAndPermissionAreNullNotZero(t *testing.T) {
	in := baseReportInput()
	in.attendanceAllowed, in.attendanceRate, in.focusAvg, in.prevFocusAvg, in.labelCounts = false, nil, nil, nil, map[string]int{}
	r := buildChildReport(in)
	if r.Attendance.Value != nil || !strings.Contains(r.Attendance.Text, "chưa được cấp quyền") {
		t.Errorf("attendance khi tắt quyền: %+v", r.Attendance)
	}
	if r.Focus.Value != nil || r.Attitude.Value != nil {
		t.Errorf("thiếu dữ liệu phải null: focus=%+v attitude=%+v", r.Focus, r.Attitude)
	}
}
