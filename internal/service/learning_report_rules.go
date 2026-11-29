package service

import (
	"fmt"
	"strings"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Phần THUẦN của báo cáo phụ huynh rule-based (contract C1 ai-report; quyết định user: không AI). Văn bản sinh theo mẫu từ
// số liệu insight + focus + chuyên cần. Tách riêng để test bằng số liệu cố định.

const (
	RiskLow    = "low"
	RiskMedium = "medium"
	RiskHigh   = "high"

	// reportGoalMinutesPerDay: hệ thống chưa có mục tiêu do phụ huynh đặt, nên dùng mặc định 30 phút/ngày (mức tự học thêm
	// thường được khuyến nghị cho học sinh phổ thông). Mục tiêu kỳ = 30 × số ngày của kỳ.
	reportGoalMinutesPerDay = 30
	// Tín hiệu rủi ro (mỗi tín hiệu +1):
	//  1. Không học ≥ 3 ngày liên tiếp tính tới hôm nay (hoặc chưa từng học).
	//  2. Điểm tập trung trung bình giảm ≥ 10 điểm so với kỳ trước.
	//  3. Số bài quá hạn tăng so với kỳ trước.
	//  4. Chuyên cần < 80% (cùng ngưỡng insight).
	//  5. Điểm trung bình giảm > 10% tương đối (cùng ngưỡng insight).
	// risk_level: 0 tín hiệu = low, 1 = medium, ≥ 2 = high; riêng không học ≥ 7 ngày là high ngay (bỏ học cả tuần).
	riskInactiveDays       = 3
	riskInactiveDaysSevere = 7
	riskFocusDropPoints    = 10.0
)

type childReportInput struct {
	periodLabel            string
	days                   int
	attendanceAllowed      bool
	attendanceRate         *float64
	avgScore, prevAvgScore *float64
	overdue, prevOverdue   int
	focusAvg, prevFocusAvg *float64
	studyMinutes           int
	labelCounts            map[string]int
	inactiveDays           *int // nil = chưa từng có hoạt động học
}

func buildChildReport(in childReportInput) dto.ChildAIReportDTO {
	out := dto.ChildAIReportDTO{Source: LearningSourceRuleBased}
	out.Attendance = attendanceMetric(in)
	out.Attitude = attitudeMetric(in)
	out.Focus = focusMetric(in)
	goal := reportGoalMinutesPerDay * in.days
	pct := round1(float64(in.studyMinutes) / float64(goal) * 100)
	out.ProgressVsGoal = dto.ReportMetricDTO{Value: &pct,
		Text: fmt.Sprintf("Đã học %d phút / mục tiêu %d phút (%.0f%%) trong %s; mục tiêu mặc định %d phút mỗi ngày.",
			in.studyMinutes, goal, pct, in.periodLabel, reportGoalMinutesPerDay)}
	reasons := riskReasons(in)
	out.RiskLevel = riskLevel(in, len(reasons))
	out.Summary = reportSummary(in, out, reasons)
	return out
}

func attendanceMetric(in childReportInput) dto.ReportMetricDTO {
	switch {
	case !in.attendanceAllowed:
		return dto.ReportMetricDTO{Text: "Phụ huynh chưa được cấp quyền xem chuyên cần của con."}
	case in.attendanceRate == nil:
		return dto.ReportMetricDTO{Text: fmt.Sprintf("Chưa có buổi học nào được điểm danh trong %s.", in.periodLabel)}
	}
	text := fmt.Sprintf("Con có mặt hoặc đi muộn ở %.1f%% số buổi đã điểm danh.", *in.attendanceRate)
	if *in.attendanceRate < insightLowAttendancePct {
		text += fmt.Sprintf(" Dưới mức %.0f%%, cần nhắc con đi học đều.", insightLowAttendancePct)
	}
	return dto.ReportMetricDTO{Value: in.attendanceRate, Text: text}
}

// attitudeMetric: value = % phiên được gắn nhãn effective trong số phiên có nhãn.
func attitudeMetric(in childReportInput) dto.ReportMetricDTO {
	total := 0
	for _, n := range in.labelCounts {
		total += n
	}
	overdueText := ""
	if in.overdue > 0 {
		overdueText = fmt.Sprintf(" Có %d bài tập quá hạn chưa nộp.", in.overdue)
	}
	if total == 0 {
		return dto.ReportMetricDTO{Text: "Chưa có phiên học nào đủ dài (từ 1 phút) để đánh giá thái độ học." + overdueText}
	}
	pct := round1(float64(in.labelCounts[model.LearningLabelEffective]) / float64(total) * 100)
	return dto.ReportMetricDTO{Value: &pct, Text: fmt.Sprintf("%.0f%% phiên học hiệu quả; %d phiên mất tập trung, %d phiên học lướt, %d phiên bỏ dở.%s",
		pct, in.labelCounts[model.LearningLabelDistracted], in.labelCounts[model.LearningLabelSuperficial],
		in.labelCounts[model.LearningLabelAbandoned], overdueText)}
}

func focusMetric(in childReportInput) dto.ReportMetricDTO {
	if in.focusAvg == nil {
		return dto.ReportMetricDTO{Text: fmt.Sprintf("Chưa có dữ liệu tập trung trong %s.", in.periodLabel)}
	}
	text := fmt.Sprintf("Điểm tập trung trung bình %.1f/100", *in.focusAvg)
	if in.prevFocusAvg != nil {
		text += fmt.Sprintf(" (kỳ trước %.1f)", *in.prevFocusAvg)
	}
	return dto.ReportMetricDTO{Value: in.focusAvg, Text: text + "."}
}

func riskReasons(in childReportInput) []string {
	reasons := []string{}
	switch {
	case in.inactiveDays == nil:
		reasons = append(reasons, "con chưa có hoạt động học nào")
	case *in.inactiveDays >= riskInactiveDays:
		reasons = append(reasons, fmt.Sprintf("con không học %d ngày liên tiếp", *in.inactiveDays))
	}
	if in.focusAvg != nil && in.prevFocusAvg != nil && *in.prevFocusAvg-*in.focusAvg >= riskFocusDropPoints {
		reasons = append(reasons, fmt.Sprintf("điểm tập trung giảm từ %.1f xuống %.1f", *in.prevFocusAvg, *in.focusAvg))
	}
	if in.overdue > in.prevOverdue {
		reasons = append(reasons, fmt.Sprintf("bài quá hạn tăng từ %d lên %d", in.prevOverdue, in.overdue))
	}
	if in.attendanceRate != nil && *in.attendanceRate < insightLowAttendancePct {
		reasons = append(reasons, fmt.Sprintf("chuyên cần chỉ %.1f%%", *in.attendanceRate))
	}
	if in.avgScore != nil && in.prevAvgScore != nil && *in.prevAvgScore > 0 &&
		(*in.prevAvgScore-*in.avgScore) / *in.prevAvgScore > insightScoreDropRatio {
		reasons = append(reasons, fmt.Sprintf("điểm trung bình giảm từ %.1f xuống %.1f", *in.prevAvgScore, *in.avgScore))
	}
	return reasons
}

func riskLevel(in childReportInput, signals int) string {
	switch {
	case in.inactiveDays != nil && *in.inactiveDays >= riskInactiveDaysSevere, signals >= 2:
		return RiskHigh
	case signals == 1:
		return RiskMedium
	}
	return RiskLow
}

var riskLevelText = map[string]string{RiskLow: "thấp", RiskMedium: "trung bình", RiskHigh: "cao"}

func reportSummary(in childReportInput, out dto.ChildAIReportDTO, reasons []string) string {
	focus := "chưa có dữ liệu tập trung"
	if in.focusAvg != nil {
		focus = fmt.Sprintf("điểm tập trung trung bình %.1f/100", *in.focusAvg)
	}
	attendance := "chưa có dữ liệu chuyên cần"
	if in.attendanceRate != nil {
		attendance = fmt.Sprintf("chuyên cần %.1f%%", *in.attendanceRate)
	}
	s := fmt.Sprintf("Trong %s, con học %d phút, %s, %s. Mức cần quan tâm: %s", in.periodLabel, in.studyMinutes, focus,
		attendance, riskLevelText[out.RiskLevel])
	if len(reasons) > 0 {
		s += " vì " + strings.Join(reasons, "; ")
	}
	return s + "."
}
