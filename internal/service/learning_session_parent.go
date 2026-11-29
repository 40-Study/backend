package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// learningStaleAfter: phiên mở mà 30 phút không có sự kiện coi như đã kết thúc (tab đóng, beacon end không tới). Đọc series
// sẽ chốt hộ với ended_at = lần hoạt động cuối, để thời gian học của con không biến mất khỏi báo cáo phụ huynh.
const learningStaleAfter = 30 * time.Minute

func errInvalidInsightPeriod() error {
	return apperr.BadRequestCode("ERR_INVALID_PERIOD", "Kỳ thống kê không hợp lệ. Dùng week hoặc month.")
}

// endedSessions: phiên đã chốt của con trong [from, to), sau khi chốt hộ phiên bỏ dở / tính lại phiên có lô tới muộn.
func (s *LearningSessionService) endedSessions(ctx context.Context, childID uuid.UUID, from, to time.Time) ([]model.LearningSession, error) {
	if err := s.settleSessions(ctx, childID, from, to); err != nil {
		return nil, err
	}
	return s.repo.ListEnded(ctx, childID, from, to)
}

// settleSessions: chốt hộ phiên bỏ treo (> 30 phút không sự kiện) và tính lại phiên có recompute_pending trong [from, to).
func (s *LearningSessionService) settleSessions(ctx context.Context, childID uuid.UUID, from, to time.Time) error {
	stale, err := s.repo.ListStaleOpen(ctx, childID, from, to, s.now().Add(-learningStaleAfter))
	if err != nil {
		return err
	}
	for i := range stale {
		endAt := stale[i].CreatedAt
		if stale[i].LastEventAt != nil {
			endAt = *stale[i].LastEventAt
		}
		if err := s.finalize(ctx, &stale[i], endAt); err != nil {
			return fmt.Errorf("finalize stale learning session: %w", err)
		}
	}
	// Phiên có lô sự kiện tới muộn (trong ân hạn sau end) mà học viên chưa gọi end lại: tính lại ở đây.
	pending, err := s.repo.ListPendingRecompute(ctx, childID, from, to)
	if err != nil {
		return err
	}
	for i := range pending {
		if err := s.finalize(ctx, &pending[i], *pending[i].EndedAt); err != nil {
			return fmt.Errorf("recompute learning session: %w", err)
		}
	}
	return nil
}

// sessionAggregate: điểm tập trung trung bình (phiên có điểm) + tổng phút active + đếm nhãn, trên các phiên trong [from, to).
type sessionAggregate struct {
	focusAvg     *float64
	studyMinutes int
	labels       map[string]int
}

func aggregateSessions(sessions []model.LearningSession, from, to time.Time) sessionAggregate {
	agg := sessionAggregate{labels: map[string]int{}}
	sum, n, activeSeconds := 0, 0, 0
	for _, sess := range sessions {
		if sess.CreatedAt.Before(from) || !sess.CreatedAt.Before(to) {
			continue
		}
		activeSeconds += sess.ActiveSeconds
		if sess.FocusScore != nil {
			sum += *sess.FocusScore
			n++
		}
		if sess.Label != nil {
			agg.labels[*sess.Label]++
		}
	}
	agg.studyMinutes = activeSeconds / 60
	if n > 0 {
		v := round1(float64(sum) / float64(n))
		agg.focusAvg = &v
	}
	return agg
}

// ChildFocusSeries GET /parent/children/:id/focus — cùng khung kỳ với insight (week = 7 mốc ngày, month = 4 mốc tuần).
func (s *LearningSessionService) ChildFocusSeries(ctx context.Context, parentID, childID uuid.UUID, period string) (*dto.ChildFocusSeriesDTO, error) {
	if period == "" {
		period = InsightPeriodWeek
	}
	w, ok := newInsightWindow(period, s.now())
	if !ok {
		return nil, errInvalidInsightPeriod()
	}
	if _, err := s.parent.childRelationWithProgress(ctx, parentID, childID); err != nil {
		return nil, err
	}
	sessions, err := s.endedSessions(ctx, childID, w.from, w.to)
	if err != nil {
		return nil, err
	}
	out := &dto.ChildFocusSeriesDTO{Period: period, Series: make([]dto.ChildFocusPointDTO, 0, w.buckets)}
	for i := 0; i < w.buckets; i++ {
		start := w.from.Add(w.step * time.Duration(i))
		agg := aggregateSessions(sessions, start, start.Add(w.step))
		out.Series = append(out.Series, dto.ChildFocusPointDTO{BucketStart: start.In(sessionDayZone).Format("2006-01-02"),
			FocusScore: agg.focusAvg, StudyMinutes: agg.studyMinutes})
	}
	return out, nil
}

// ChildAIReport GET /parent/children/:id/ai-report — báo cáo RULE-BASED (learning_report_rules.go).
func (s *LearningSessionService) ChildAIReport(ctx context.Context, parentID, childID uuid.UUID, period string) (*dto.ChildAIReportDTO, error) {
	if period == "" {
		period = InsightPeriodWeek
	}
	// GetChildInsights kiểm kỳ + liên kết PH–con + quyền xem tiến độ, và đã tôn trọng quyền xem điểm/chuyên cần (null khi tắt).
	insights, err := s.parent.GetChildInsights(ctx, parentID, childID, period)
	if err != nil {
		return nil, err
	}
	relation, err := s.parent.childRelationWithProgress(ctx, parentID, childID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	w, _ := newInsightWindow(period, now) // period đã được GetChildInsights kiểm
	sessions, err := s.endedSessions(ctx, childID, w.prevFrom, w.to)
	if err != nil {
		return nil, err
	}
	overdueTo := w.from
	prevOverdue, err := s.parent.readRepo.CountChildOverdueBetween(ctx, childID, w.prevFrom, overdueTo)
	if err != nil {
		return nil, fmt.Errorf("count previous overdue: %w", err)
	}
	inactive, err := s.inactiveDays(ctx, childID, now)
	if err != nil {
		return nil, err
	}
	cur, prev := aggregateSessions(sessions, w.from, w.to), aggregateSessions(sessions, w.prevFrom, w.from)
	m := insights.Metrics
	report := buildChildReport(childReportInput{
		periodLabel: w.label, days: int(w.to.Sub(w.from).Hours() / 24), attendanceAllowed: relation.CanViewAttendance,
		attendanceRate: m.AttendanceRate.Value, avgScore: m.AverageScore.Value, prevAvgScore: m.AverageScore.Previous,
		overdue: m.OverdueCount.Value, prevOverdue: int(prevOverdue), focusAvg: cur.focusAvg, prevFocusAvg: prev.focusAvg,
		studyMinutes: cur.studyMinutes, labelCounts: cur.labels, inactiveDays: inactive,
	})
	report.GeneratedAt = now.UTC()
	return &report, nil
}

// inactiveDays: số ngày (giờ Việt Nam) từ ngày hoạt động học cuối tới hôm nay; học hôm nay = 0. nil = chưa từng học.
func (s *LearningSessionService) inactiveDays(ctx context.Context, childID uuid.UUID, now time.Time) (*int, error) {
	last, err := s.repo.LastStudyActivityAt(ctx, childID)
	if err != nil || last == nil {
		return nil, err
	}
	day := func(t time.Time) time.Time {
		l := t.In(sessionDayZone)
		return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, sessionDayZone)
	}
	d := int(day(now).Sub(day(*last)).Hours() / 24)
	if d < 0 {
		d = 0
	}
	return &d, nil
}
