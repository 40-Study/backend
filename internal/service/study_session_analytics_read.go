package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

const (
	// recoveryWindow: bins that arrive within this long after a quiz submit measure how well the learner refocused.
	// The extra slack covers the delay between a 30-second bin ending and the client flushing it.
	recoveryWindow = 120*time.Second + 30*time.Second
	// recoveredFocusScore: a post-quiz average at or above this counts as "refocused" (below it is the drift threshold).
	recoveredFocusScore = 55.0
)

type AnalyticsBin struct {
	BinStartSec        int      `json:"bin_start_sec"`
	OnTabSeconds       float64  `json:"on_tab_seconds"`
	GazeAlignedSeconds *float64 `json:"gaze_aligned_seconds"`
	TakingNotesSeconds float64  `json:"taking_notes_seconds"`
	LookAwaySeconds    float64  `json:"look_away_seconds"`
	FaceAbsentSeconds  float64  `json:"face_absent_seconds"`
	DrowsySeconds      float64  `json:"drowsy_seconds"`
	InteractionCount   int      `json:"interaction_count"`
	FocusScore         float64  `json:"focus_score"`
	State              string   `json:"state"`
	CameraMode         string   `json:"camera_mode"`
	CalibrationQuality string   `json:"calibration_quality"`
}

type AnalyticsKPIs struct {
	FocusScore     float64  `json:"focus_score"`
	OnTabPct       float64  `json:"on_tab_pct"`
	GazeAlignedPct *float64 `json:"gaze_aligned_pct"`
	QuizCorrect    int      `json:"quiz_correct"`
	QuizTotal      int      `json:"quiz_total"`
	RecoveryRate   *float64 `json:"recovery_rate"`
}

type AnalyticsIntervention struct {
	ID                    string                   `json:"id"`
	TriggerSec            float64                  `json:"trigger_sec"`
	Reason                string                   `json:"reason"`
	IssuedAt              time.Time                `json:"issued_at"`
	Correct               int                      `json:"correct"`
	Total                 int                      `json:"total"`
	ResponseSeconds       float64                  `json:"response_seconds"`
	TimedOut              bool                     `json:"timed_out"`
	PostQuizRecoveryScore *float64                 `json:"post_quiz_recovery_score"`
	WeakConcepts          []string                 `json:"weak_concepts"`
	Questions             []InterventionResultItem `json:"questions"`
}

type AnalyticsChapter struct {
	Index     int          `json:"index"`
	Start     float64      `json:"start"`
	End       float64      `json:"end"`
	Title     string       `json:"title"`
	KeyPoints []string     `json:"key_points"`
	StudentQA []archivedQA `json:"student_qas"`
	Concepts  []string     `json:"concepts"`
}

// ClassHeatmapCell: one minute-ish bin averaged over every learner of the scope. Teachers only.
type ClassHeatmapCell struct {
	BinStartSec   int     `json:"bin_start_sec"`
	AvgFocusScore float64 `json:"avg_focus_score"`
	Learners      int     `json:"learners"`
	Distracted    int     `json:"distracted"`
}

type SessionAnalytics struct {
	KPIs              AnalyticsKPIs           `json:"kpis"`
	AttentionBins     []AnalyticsBin          `json:"attention_bins"`
	QuizInterventions []AnalyticsIntervention `json:"quiz_interventions"`
	Chapters          []AnalyticsChapter      `json:"chapters"`
	// ClassHeatmap is only filled for a course/class teacher or admin.
	ClassHeatmap []ClassHeatmapCell `json:"class_heatmap,omitempty"`
}

func studyPercent(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}
	return round1(math.Min(100, 100*part/whole))
}

// cameraSeconds is the time the camera produced gaze data: gaze aligned, taking notes, looking away, face absent and
// drowsy partition camera-on time (the web attention-bins cameraSeconds sums the same five). The AI coach uses the same
// definition, so the KPI and the report agree. Leaving drowsy out would inflate the gaze-aligned percentage.
func cameraSeconds(b AnalyticsBin) float64 {
	if b.CameraMode != "on" {
		return 0
	}
	return b.GazeAlignedSecondsValue() + b.TakingNotesSeconds + b.LookAwaySeconds + b.FaceAbsentSeconds + b.DrowsySeconds
}

// GazeAlignedSecondsValue is the gaze seconds, 0 when the camera was off (the field is null then).
func (b AnalyticsBin) GazeAlignedSecondsValue() float64 {
	if b.GazeAlignedSeconds == nil {
		return 0
	}
	return *b.GazeAlignedSeconds
}

func computeKPIs(bins []AnalyticsBin, qis []AnalyticsIntervention) AnalyticsKPIs {
	var k AnalyticsKPIs
	var focus, onTab, gaze, camera float64
	for _, b := range bins {
		focus += b.FocusScore
		onTab += b.OnTabSeconds
		gaze += b.GazeAlignedSecondsValue()
		camera += cameraSeconds(b)
	}
	if len(bins) > 0 {
		k.FocusScore = round1(focus / float64(len(bins)))
		k.OnTabPct = studyPercent(onTab, attentionBinSeconds*float64(len(bins)))
	}
	if camera > 0 {
		g := studyPercent(gaze, camera)
		k.GazeAlignedPct = &g
	}
	measured, recovered := 0, 0
	for _, q := range qis {
		k.QuizCorrect += q.Correct
		k.QuizTotal += q.Total
		if q.PostQuizRecoveryScore != nil {
			measured++
			if *q.PostQuizRecoveryScore >= recoveredFocusScore {
				recovered++
			}
		}
	}
	if measured > 0 {
		r := studyPercent(float64(recovered), float64(measured))
		k.RecoveryRate = &r
	}
	return k
}

// fillRecovery computes post_quiz_recovery_score for submitted sets whose recovery window has closed, then keeps it.
func (s *StudySessionAnalyticsService) fillRecovery(ctx context.Context, userID uuid.UUID, sc analyticsScope, rows []model.SessionQuizIntervention) error {
	now := s.now()
	for i := range rows {
		row := &rows[i]
		if row.PostQuizRecoveryScore != nil || row.SubmittedAt == nil || now.Before(row.SubmittedAt.Add(recoveryWindow)) {
			continue
		}
		var avg struct {
			Score *float64
			N     int
		}
		if err := s.db.WithContext(ctx).Model(&model.SessionAttentionBin{}).Select("AVG(focus_score) AS score, COUNT(*) AS n").
			Where("user_id = ? AND scope_type = ? AND scope_id = ? AND created_at > ? AND created_at <= ?", userID, sc.Type, sc.ID,
				*row.SubmittedAt, row.SubmittedAt.Add(recoveryWindow)).Scan(&avg).Error; err != nil {
			return fmt.Errorf("compute recovery score: %w", err)
		}
		if avg.N == 0 || avg.Score == nil {
			continue
		}
		score := round1(*avg.Score)
		if err := s.db.WithContext(ctx).Model(&model.SessionQuizIntervention{}).Where("id = ?", row.ID).Update("post_quiz_recovery_score", score).Error; err != nil {
			return fmt.Errorf("store recovery score: %w", err)
		}
		row.PostQuizRecoveryScore = &score
	}
	return nil
}

// GetAnalytics assembles the session analytics of `target` in the scope for a caller allowed to see them.
func (s *StudySessionAnalyticsService) GetAnalytics(ctx context.Context, scope StudyScope, caller uuid.UUID, admin bool, target uuid.UUID) (*SessionAnalytics, error) {
	viewer, err := s.authorizeAnalytics(ctx, scope, caller, admin, target)
	if err != nil {
		return nil, err
	}
	sc, _ := scopeFromStudy(scope)
	out, err := s.loadAnalytics(ctx, scope, sc, target)
	if err != nil {
		return nil, err
	}
	if viewer.Teacher {
		if out.ClassHeatmap, err = s.classHeatmap(ctx, sc); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// loadAnalytics reads bins, submitted interventions (recovery filled in) and chapters. No access check: callers do it.
func (s *StudySessionAnalyticsService) loadAnalytics(ctx context.Context, scope StudyScope, sc analyticsScope, target uuid.UUID) (*SessionAnalytics, error) {
	if err := s.finalizeExpired(ctx, target, sc); err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var binRows []model.SessionAttentionBin
	if err := db.Where("user_id = ? AND scope_type = ? AND scope_id = ?", target, sc.Type, sc.ID).Order("bin_start_sec").Find(&binRows).Error; err != nil {
		return nil, fmt.Errorf("list attention bins: %w", err)
	}
	var qiRows []model.SessionQuizIntervention
	if err := db.Where("user_id = ? AND scope_type = ? AND scope_id = ? AND status = ?", target, sc.Type, sc.ID, model.InterventionStatusSubmitted).
		Order("issued_at").Find(&qiRows).Error; err != nil {
		return nil, fmt.Errorf("list interventions: %w", err)
	}
	if err := s.fillRecovery(ctx, target, sc, qiRows); err != nil {
		return nil, err
	}
	out := &SessionAnalytics{AttentionBins: make([]AnalyticsBin, 0, len(binRows)), QuizInterventions: make([]AnalyticsIntervention, 0, len(qiRows))}
	for _, b := range binRows {
		out.AttentionBins = append(out.AttentionBins, AnalyticsBin{BinStartSec: b.BinStartSec, OnTabSeconds: b.OnTabSeconds, GazeAlignedSeconds: b.GazeAlignedSeconds,
			TakingNotesSeconds: b.TakingNotesSeconds, LookAwaySeconds: b.LookAwaySeconds, FaceAbsentSeconds: b.FaceAbsentSeconds, DrowsySeconds: b.DrowsySeconds,
			InteractionCount: b.InteractionCount, FocusScore: b.FocusScore, State: b.State, CameraMode: b.CameraMode, CalibrationQuality: b.CalibrationQuality})
	}
	for _, row := range qiRows {
		qi, err := interventionView(row)
		if err != nil {
			return nil, err
		}
		out.QuizInterventions = append(out.QuizInterventions, qi)
	}
	out.KPIs = computeKPIs(out.AttentionBins, out.QuizInterventions)
	var err error
	if out.Chapters, err = s.chaptersFor(ctx, scope, sc, target); err != nil {
		return nil, err
	}
	return out, nil
}

func interventionView(row model.SessionQuizIntervention) (AnalyticsIntervention, error) {
	qi := AnalyticsIntervention{ID: row.ID.String(), TriggerSec: row.TriggerSec, Reason: row.Reason, IssuedAt: row.IssuedAt, Correct: row.Correct,
		Total: row.Total, ResponseSeconds: row.ResponseSeconds, TimedOut: row.TimedOut, PostQuizRecoveryScore: row.PostQuizRecoveryScore,
		WeakConcepts: []string{}, Questions: []InterventionResultItem{}}
	if len(row.WeakConcepts) > 0 {
		if err := json.Unmarshal(row.WeakConcepts, &qi.WeakConcepts); err != nil {
			return qi, fmt.Errorf("decode weak concepts: %w", err)
		}
	}
	if len(row.Results) > 0 {
		if err := json.Unmarshal(row.Results, &qi.Questions); err != nil {
			return qi, fmt.Errorf("decode intervention results: %w", err)
		}
	}
	return qi, nil
}

// chaptersFor reads the archived chapters, falling back to the live Redis context while the session is still running.
func (s *StudySessionAnalyticsService) chaptersFor(ctx context.Context, scope StudyScope, sc analyticsScope, target uuid.UUID) ([]AnalyticsChapter, error) {
	var rows []model.SessionChapterSummary
	if err := s.db.WithContext(ctx).Where("scope_type = ? AND scope_id = ?", sc.Type, sc.ID).Order("chapter_index").Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("list chapters: %w", err)
	}
	out := make([]AnalyticsChapter, 0, len(rows))
	for _, r := range rows {
		ch := AnalyticsChapter{Index: r.ChapterIndex, Start: r.StartSec, End: r.EndSec, Title: r.Title, KeyPoints: []string{}, StudentQA: []archivedQA{}, Concepts: []string{}}
		for dst, src := range map[interface{}][]byte{&ch.KeyPoints: r.KeyPoints, &ch.StudentQA: r.StudentQAs, &ch.Concepts: r.Concepts} {
			if err := json.Unmarshal(src, dst); err != nil {
				return nil, fmt.Errorf("decode chapter %d: %w", r.ChapterIndex, err)
			}
		}
		out = append(out, ch)
	}
	if len(out) > 0 {
		return out, nil
	}
	key, err := StudyScopeKey(scope, target)
	if err != nil {
		return out, nil
	}
	if lec := s.loadArchiveContext(ctx, key); lec != nil {
		for _, c := range lec.Chapters {
			out = append(out, AnalyticsChapter{Index: c.Index, Start: c.Start, End: c.End, Title: c.Title,
				KeyPoints: nonNil(c.KeyPoints), StudentQA: nonNilQA(c.QAs), Concepts: nonNil(c.Concepts)})
		}
	}
	return out, nil
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func nonNilQA(v []archivedQA) []archivedQA {
	if v == nil {
		return []archivedQA{}
	}
	return v
}

func (s *StudySessionAnalyticsService) classHeatmap(ctx context.Context, sc analyticsScope) ([]ClassHeatmapCell, error) {
	cells := []ClassHeatmapCell{}
	err := s.db.WithContext(ctx).Model(&model.SessionAttentionBin{}).
		Select("bin_start_sec, AVG(focus_score) AS avg_focus_score, COUNT(DISTINCT user_id) AS learners, COUNT(*) FILTER (WHERE state = 'distracted') AS distracted").
		Where("scope_type = ? AND scope_id = ?", sc.Type, sc.ID).Group("bin_start_sec").Order("bin_start_sec").Scan(&cells).Error
	if err != nil {
		return nil, fmt.Errorf("class heatmap: %w", err)
	}
	for i := range cells {
		cells[i].AvgFocusScore = round1(cells[i].AvgFocusScore)
	}
	return cells, nil
}
