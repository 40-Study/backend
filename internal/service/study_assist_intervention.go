package service

// Two-minute intervention quiz (1..3 questions) shown when a learner drifts. The answer key and explanations stay in
// session_quiz_interventions until the learner submits (or the 2 minutes expire).

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

const (
	interventionWindow   = 300 * time.Second // transcript window ahead of the trigger
	interventionCooldown = 5 * time.Minute
	interventionTTL      = 120 * time.Second
	// interventionGrace: an unsubmitted set stays "open" this long past its deadline so the client's auto-submit still lands.
	interventionGrace    = 15 * time.Second
	interventionMaxCount = 3
	// examLookback bounds how stale an unfinished official quiz attempt may be and still count as "in an exam".
	examLookback = 6 * time.Hour
)

var errInterventionOpen = apperr.ConflictCode("STUDY_QUIZ_OPEN", "Đang có bộ câu hỏi chưa nộp.")

type InterventionTriggerRequest struct {
	StudyScope
	TriggerSec float64 `json:"trigger_sec"`
	Reason     string  `json:"reason"`
}

// InterventionQuestion is the learner-facing question: no correct_answer, no explanation.
type InterventionQuestion struct {
	ID          string   `json:"id"`
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	ConceptTag  string   `json:"concept_tag"`
	SourceStart float64  `json:"source_start"`
	SourceEnd   float64  `json:"source_end"`
}

type InterventionQuizSet struct {
	ID          string                 `json:"id"`
	IssuedAt    time.Time              `json:"issued_at"`
	Deadline    time.Time              `json:"deadline"`
	WindowStart float64                `json:"window_start"`
	WindowEnd   float64                `json:"window_end"`
	Questions   []InterventionQuestion `json:"questions"`
}

// storedInterventionQuestion is what the set persists, answer key included.
type storedInterventionQuestion struct {
	ID            string   `json:"id"`
	Question      string   `json:"question"`
	Options       []string `json:"options"`
	CorrectAnswer int      `json:"correct_answer"`
	Explanation   string   `json:"explanation"`
	ConceptTag    string   `json:"concept_tag"`
	Difficulty    string   `json:"difficulty,omitempty"`
	SourceStart   float64  `json:"source_start"`
	SourceEnd     float64  `json:"source_end"`
}

func publicInterventionSet(row model.SessionQuizIntervention) (*InterventionQuizSet, error) {
	var stored []storedInterventionQuestion
	if err := json.Unmarshal(row.Questions, &stored); err != nil {
		return nil, fmt.Errorf("decode intervention questions: %w", err)
	}
	set := &InterventionQuizSet{ID: row.ID.String(), IssuedAt: row.IssuedAt, Deadline: row.Deadline,
		WindowStart: row.WindowStart, WindowEnd: row.WindowEnd, Questions: make([]InterventionQuestion, 0, len(stored))}
	for _, q := range stored {
		set.Questions = append(set.Questions, InterventionQuestion{ID: q.ID, Question: q.Question, Options: q.Options,
			ConceptTag: q.ConceptTag, SourceStart: q.SourceStart, SourceEnd: q.SourceEnd})
	}
	return set, nil
}

// inExamMode: the learner has an unfinished official quiz attempt (contest attempts are official attempts too).
// Practice attempts and stale attempts do not count. Quizzes must never interrupt an exam.
func (s *StudySessionAnalyticsService) inExamMode(ctx context.Context, userID uuid.UUID) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("quiz_attempts").
		Where("user_id = ? AND mode = 'official' AND completed_at IS NULL AND started_at > ?", userID, s.now().Add(-examLookback)).
		Count(&n).Error
	if err != nil {
		return false, fmt.Errorf("check exam mode: %w", err)
	}
	return n > 0, nil
}

func (s *StudySessionAnalyticsService) noQuizMarker(userID uuid.UUID, sc analyticsScope) string {
	return fmt.Sprintf("study:intervention:noquiz:%s:%s:%s", userID, sc.Type, sc.ID)
}

// TriggerIntervention returns (nil, nil) when there is nothing to show: teacher, exam mode, cooldown, nothing teachable.
// A set that is still open yields 409.
func (s *StudySessionAnalyticsService) TriggerIntervention(ctx context.Context, userID uuid.UUID, admin bool, req InterventionTriggerRequest) (*InterventionQuizSet, error) {
	sc, err := scopeFromStudy(req.StudyScope)
	if err != nil {
		return nil, err
	}
	if !finite(req.TriggerSec) || req.TriggerSec < 1 || req.TriggerSec > 86400 {
		return nil, aiInvalid("Mốc thời gian không hợp lệ.")
	}
	reason := strings.TrimSpace(req.Reason)
	if utf8.RuneCountInString(reason) > 200 {
		reason = string([]rune(reason)[:200])
	}
	teacher, err := s.access(ctx, req.StudyScope, userID, admin, false)
	if err != nil {
		return nil, err
	}
	if teacher {
		return nil, nil // the quiz is for learners
	}
	if exam, err := s.inExamMode(ctx, userID); err != nil || exam {
		return nil, err
	}
	if err = s.finalizeExpired(ctx, userID, sc); err != nil {
		return nil, err
	}
	var open int64
	if err = s.db.WithContext(ctx).Model(&model.SessionQuizIntervention{}).
		Where("user_id = ? AND scope_type = ? AND scope_id = ? AND status = ?", userID, sc.Type, sc.ID, model.InterventionStatusOpen).
		Count(&open).Error; err != nil {
		return nil, fmt.Errorf("check open intervention: %w", err)
	}
	if open > 0 {
		return nil, errInterventionOpen
	}
	var last struct{ IssuedAt *time.Time }
	if err = s.db.WithContext(ctx).Model(&model.SessionQuizIntervention{}).Select("MAX(issued_at) AS issued_at").
		Where("user_id = ? AND scope_type = ? AND scope_id = ?", userID, sc.Type, sc.ID).Scan(&last).Error; err != nil {
		return nil, fmt.Errorf("read last intervention: %w", err)
	}
	now := s.now().UTC()
	if last.IssuedAt != nil && now.Sub(*last.IssuedAt) < interventionCooldown {
		return nil, nil
	}
	marker := s.noQuizMarker(userID, sc)
	if rdb := s.study.rdb; rdb != nil && rdb.Exists(ctx, marker).Val() > 0 {
		return nil, nil
	}
	key, err := StudyScopeKey(req.StudyScope, userID)
	if err != nil {
		return nil, err
	}
	windowEnd := req.TriggerSec
	windowStart := math.Max(0, windowEnd-interventionWindow.Seconds())
	segments, materials := s.interventionInput(ctx, key, windowStart, windowEnd)
	if len(segments) == 0 {
		return nil, nil
	}
	questions, err := s.generateIntervention(ctx, windowStart, windowEnd, segments, materials)
	if err != nil {
		return nil, err
	}
	if len(questions) == 0 {
		if rdb := s.study.rdb; rdb != nil {
			rdb.Set(ctx, marker, "1", 90*time.Second)
		}
		return nil, nil
	}
	raw, _ := json.Marshal(questions)
	// The 2 minutes start when the learner can see the questions, not when generation began, so slow AI never eats
	// into the learner's time. The client runs its timer from deadline - issued_at.
	now = s.now().UTC()
	row := model.SessionQuizIntervention{UserID: userID, ScopeType: sc.Type, ScopeID: sc.ID, TriggerSec: req.TriggerSec, Reason: reason,
		IssuedAt: now, Deadline: now.Add(interventionTTL), WindowStart: windowStart, WindowEnd: windowEnd,
		Questions: datatypes.JSON(raw), Status: model.InterventionStatusOpen, Total: len(questions)}
	if err = s.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, errInterventionOpen // a concurrent trigger won the race
		}
		return nil, fmt.Errorf("store intervention: %w", err)
	}
	return publicInterventionSet(row)
}
