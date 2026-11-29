package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// GetChildInsights: tổng hợp xu hướng học tập của con theo kỳ (#10). Khung thời gian và luật: parent_child_insights_rules.go.
// Điểm chỉ tính khi phụ huynh có quyền xem điểm, chuyên cần khi có quyền xem điểm danh — thiếu quyền thì giá trị null
// (không phải 0, để mobile không vẽ nhầm "con được 0 điểm").
func (s *ParentChildService) GetChildInsights(ctx context.Context, parentID, childID uuid.UUID, period string) (*dto.ParentChildInsightsDto, error) {
	if period == "" {
		period = InsightPeriodWeek
	}
	now := s.now()
	w, ok := newInsightWindow(period, now)
	if !ok {
		return nil, apperr.BadRequestCode("ERR_INVALID_PERIOD", "Kỳ thống kê không hợp lệ. Dùng week hoặc month.")
	}
	relation, err := s.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}

	// Một lần đọc cho cả kỳ trước + kỳ này; chia ra ở dưới.
	var grades []repository.ChildGradePoint
	if relation.CanViewGrades {
		if grades, err = s.readRepo.ListChildGradesBetween(ctx, childID, w.prevFrom, w.to); err != nil {
			return nil, fmt.Errorf("failed to get grades: %w", err)
		}
	}
	subs, err := s.readRepo.ListChildSubmissionsBetween(ctx, childID, w.from, w.to)
	if err != nil {
		return nil, fmt.Errorf("failed to get submissions: %w", err)
	}
	overdueTo := w.to
	if now.Before(overdueTo) {
		overdueTo = now // bài có hạn sau thời điểm hiện tại chưa thể quá hạn
	}
	overdue, err := s.readRepo.CountChildOverdueBetween(ctx, childID, w.from, overdueTo)
	if err != nil {
		return nil, fmt.Errorf("failed to count overdue assignments: %w", err)
	}

	avg := averageGradePercent(gradesBetween(grades, w.from, w.to))
	prevAvg := averageGradePercent(gradesBetween(grades, w.prevFrom, w.from))
	var attendance, prevAttendance *float64
	if relation.CanViewAttendance {
		if attendance, err = s.attendanceRate(ctx, childID, w.from, w.to); err != nil {
			return nil, err
		}
		if prevAttendance, err = s.attendanceRate(ctx, childID, w.prevFrom, w.from); err != nil {
			return nil, err
		}
	}
	submitted := distinctAssignments(subs, w.from, w.to)

	out := &dto.ParentChildInsightsDto{
		Period:        period,
		Range:         dto.InsightRangeDto{From: w.from, To: w.to},
		PreviousRange: dto.InsightRangeDto{From: w.prevFrom, To: w.from},
		Metrics: dto.InsightMetricsDto{
			AverageScore: dto.InsightTrendMetricDto{Value: avg, Previous: prevAvg, Trend: insightTrend(avg, prevAvg),
				Formula: fmt.Sprintf("Trung bình (điểm ÷ điểm tối đa × 100) của các bài được chấm trong %s, so với %s liền trước.", w.label, w.label)},
			SubmittedCount: dto.InsightCountMetricDto{Value: submitted,
				Formula: fmt.Sprintf("Số bài tập khác nhau con đã nộp ít nhất một lần trong %s.", w.label)},
			OverdueCount: dto.InsightCountMetricDto{Value: int(overdue),
				Formula: fmt.Sprintf("Số bài tập có hạn nộp trong %s, đã qua hạn mà con chưa nộp lần nào.", w.label)},
			AttendanceRate: dto.InsightTrendMetricDto{Value: attendance, Previous: prevAttendance, Trend: insightTrend(attendance, prevAttendance),
				Formula: fmt.Sprintf("(Số buổi có mặt + đi muộn) ÷ số buổi đã điểm danh × 100 trong %s, so với %s liền trước.", w.label, w.label)},
		},
		Series: make([]dto.InsightSeriesPointDto, 0, w.buckets),
		Notes:  buildInsightNotes(insightNoteInput{avg: avg, prevAvg: prevAvg, submitted: submitted, overdue: int(overdue), attendanceRate: attendance}),
	}
	for i := 0; i < w.buckets; i++ {
		start := w.from.Add(w.step * time.Duration(i))
		end := start.Add(w.step)
		out.Series = append(out.Series, dto.InsightSeriesPointDto{
			BucketStart: start, AverageScore: averageGradePercent(gradesBetween(grades, start, end)),
			SubmittedCount: distinctAssignments(subs, start, end),
		})
	}
	return out, nil
}

// attendanceRate: cùng công thức attendanceStatsFromCounts (có mặt + muộn) / tổng; nil khi kỳ không có buổi nào.
func (s *ParentChildService) attendanceRate(ctx context.Context, childID uuid.UUID, from, to time.Time) (*float64, error) {
	// class_sessions.date là ngày theo giờ Việt Nam; from/to đã là nửa đêm giờ Việt Nam nên cắt theo ngày là khớp.
	counts, err := s.readRepo.CountChildAttendanceBetween(ctx, childID, from.Format("2006-01-02"), to.Format("2006-01-02"))
	if err != nil {
		return nil, fmt.Errorf("failed to count attendance: %w", err)
	}
	stats := attendanceStatsFromCounts(counts)
	if stats.TotalSessions == 0 {
		return nil, nil
	}
	v := round1(stats.AttendanceRate)
	return &v, nil
}

func gradesBetween(points []repository.ChildGradePoint, from, to time.Time) []repository.ChildGradePoint {
	out := []repository.ChildGradePoint{}
	for _, p := range points {
		if !p.GradedAt.Before(from) && p.GradedAt.Before(to) {
			out = append(out, p)
		}
	}
	return out
}

// distinctAssignments: số bài tập khác nhau có bài nộp trong [from, to) — nộp lại nhiều lần một bài chỉ tính một.
func distinctAssignments(subs []repository.ChildSubmissionPoint, from, to time.Time) int {
	seen := map[uuid.UUID]bool{}
	for _, sub := range subs {
		if !sub.CreatedAt.Before(from) && sub.CreatedAt.Before(to) {
			seen[sub.AssignmentID] = true
		}
	}
	return len(seen)
}
