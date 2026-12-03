package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// interventionLateTolerance absorbs client/server clock skew: a submit this close after the deadline is not "timed out".
const interventionLateTolerance = 5 * time.Second

type InterventionAnswer struct {
	QuestionID string `json:"question_id"`
	Choice     *int   `json:"choice"`
}

type InterventionSubmitRequest struct {
	QuizSetID string               `json:"quiz_set_id"`
	Answers   []InterventionAnswer `json:"answers"`
}

type InterventionResultItem struct {
	QuestionID    string  `json:"question_id"`
	Choice        *int    `json:"choice"`
	CorrectAnswer int     `json:"correct_answer"`
	IsCorrect     bool    `json:"is_correct"`
	Explanation   string  `json:"explanation"`
	ConceptTag    string  `json:"concept_tag"`
	SourceStart   float64 `json:"source_start"`
	SourceEnd     float64 `json:"source_end"`
}

type InterventionSubmitResult struct {
	Correct  int                      `json:"correct"`
	Total    int                      `json:"total"`
	TimedOut bool                     `json:"timed_out"`
	Results  []InterventionResultItem `json:"results"`
}

// gradeIntervention grades the whole set. A missing answer (no entry, null choice) is wrong.
func gradeIntervention(stored []storedInterventionQuestion, answers map[string]*int) ([]InterventionResultItem, int, []string) {
	results := make([]InterventionResultItem, 0, len(stored))
	correct := 0
	weak, seen := []string{}, map[string]bool{}
	for _, q := range stored {
		choice := answers[q.ID]
		ok := choice != nil && *choice == q.CorrectAnswer
		if ok {
			correct++
		} else if !seen[q.ConceptTag] {
			seen[q.ConceptTag] = true
			weak = append(weak, q.ConceptTag)
		}
		results = append(results, InterventionResultItem{QuestionID: q.ID, Choice: choice, CorrectAnswer: q.CorrectAnswer, IsCorrect: ok,
			Explanation: q.Explanation, ConceptTag: q.ConceptTag, SourceStart: q.SourceStart, SourceEnd: q.SourceEnd})
	}
	return results, correct, weak
}

func resultFromRow(row model.SessionQuizIntervention) (*InterventionSubmitResult, error) {
	out := &InterventionSubmitResult{Correct: row.Correct, Total: row.Total, TimedOut: row.TimedOut, Results: []InterventionResultItem{}}
	if err := json.Unmarshal(row.Results, &out.Results); err != nil {
		return nil, fmt.Errorf("decode intervention results: %w", err)
	}
	return out, nil
}

// SubmitIntervention grades the set once; a repeated submit returns the stored result. Answers sent after the deadline
// (the client auto-submits at 00:00) still count, but the result is flagged timed_out.
func (s *StudySessionAnalyticsService) SubmitIntervention(ctx context.Context, userID uuid.UUID, req InterventionSubmitRequest) (*InterventionSubmitResult, error) {
	id, err := uuid.Parse(req.QuizSetID)
	if err != nil {
		return nil, aiInvalid("Mã bộ câu hỏi không hợp lệ.")
	}
	var row model.SessionQuizIntervention
	if err = s.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperr.NotFound("Không tìm thấy bộ câu hỏi.")
		}
		return nil, fmt.Errorf("load intervention: %w", err)
	}
	if row.Status == model.InterventionStatusSubmitted {
		return resultFromRow(row)
	}
	var stored []storedInterventionQuestion
	if err = json.Unmarshal(row.Questions, &stored); err != nil {
		return nil, fmt.Errorf("decode intervention questions: %w", err)
	}
	known := map[string]bool{}
	for _, q := range stored {
		known[q.ID] = true
	}
	answers := map[string]*int{}
	for _, a := range req.Answers {
		if !known[a.QuestionID] || (a.Choice != nil && (*a.Choice < 0 || *a.Choice > 3)) {
			return nil, aiInvalid("Đáp án không hợp lệ.")
		}
		answers[a.QuestionID] = a.Choice
	}
	now := s.now().UTC()
	results, correct, weak := gradeIntervention(stored, answers)
	timedOut := now.After(row.Deadline.Add(interventionLateTolerance))
	return s.storeGraded(ctx, row, now, results, correct, weak, timedOut, req.Answers)
}

// storeGraded writes the grade only while the set is still open, so two racing submits keep the first one.
func (s *StudySessionAnalyticsService) storeGraded(ctx context.Context, row model.SessionQuizIntervention, at time.Time,
	results []InterventionResultItem, correct int, weak []string, timedOut bool, answers []InterventionAnswer) (*InterventionSubmitResult, error) {
	resultsRaw, _ := json.Marshal(results)
	answersRaw, _ := json.Marshal(answers)
	weakRaw, _ := json.Marshal(weak)
	response := at.Sub(row.IssuedAt).Seconds()
	if response < 0 {
		response = 0
	}
	if limit := interventionTTL.Seconds(); timedOut || response > limit {
		response = limit
	}
	res := s.db.WithContext(ctx).Model(&model.SessionQuizIntervention{}).
		Where("id = ? AND status = ?", row.ID, model.InterventionStatusOpen).
		Updates(map[string]interface{}{"status": model.InterventionStatusSubmitted, "submitted_at": at, "answers": datatypes.JSON(answersRaw),
			"results": datatypes.JSON(resultsRaw), "correct": correct, "total": len(results), "timed_out": timedOut,
			"response_seconds": response, "weak_concepts": datatypes.JSON(weakRaw)})
	if res.Error != nil {
		return nil, fmt.Errorf("store intervention grade: %w", res.Error)
	}
	if res.RowsAffected == 0 { // lost the race: return what the winner stored
		var stored model.SessionQuizIntervention
		if err := s.db.WithContext(ctx).First(&stored, "id = ?", row.ID).Error; err != nil {
			return nil, fmt.Errorf("reload intervention: %w", err)
		}
		return resultFromRow(stored)
	}
	return &InterventionSubmitResult{Correct: correct, Total: len(results), TimedOut: timedOut, Results: results}, nil
}

// finalizeExpired closes sets nobody submitted (tab closed): every answer wrong, timed out, submitted at the deadline.
// It runs before a new trigger and before analytics are read, so the history is complete and a dead set never blocks.
func (s *StudySessionAnalyticsService) finalizeExpired(ctx context.Context, userID uuid.UUID, sc analyticsScope) error {
	var rows []model.SessionQuizIntervention
	if err := s.db.WithContext(ctx).
		Where("user_id = ? AND scope_type = ? AND scope_id = ? AND status = ? AND deadline < ?", userID, sc.Type, sc.ID,
			model.InterventionStatusOpen, s.now().Add(-interventionGrace)).Find(&rows).Error; err != nil {
		return fmt.Errorf("list expired interventions: %w", err)
	}
	for _, row := range rows {
		var stored []storedInterventionQuestion
		if err := json.Unmarshal(row.Questions, &stored); err != nil {
			return fmt.Errorf("decode intervention questions: %w", err)
		}
		results, correct, weak := gradeIntervention(stored, nil)
		if _, err := s.storeGraded(ctx, row, row.Deadline, results, correct, weak, true, []InterventionAnswer{}); err != nil {
			return err
		}
	}
	return nil
}
