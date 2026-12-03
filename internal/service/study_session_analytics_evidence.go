package service

// Attention, intervention-quiz and chapter evidence merged into the session-evaluation payload (bundle.session of the
// harness flow `session-evaluation`), and the end-of-session archive of the lecture context. Both hang off the existing
// session-end triggers of SessionEvaluationService.

import (
	"context"
	"log"

	"github.com/google/uuid"
)

// StudyEvidence is flattened into sessionEvalPromptPayload. It is always present so the coach can tell "no attention
// data" (empty bins, camera off) apart from a payload that predates these fields: camera_mode is "off" and
// camera_active_seconds 0 unless a bin was recorded with the camera on.
type StudyEvidence struct {
	AttentionBins       []AnalyticsBin          `json:"attention_bins"`
	QuizInterventions   []AnalyticsIntervention `json:"quiz_interventions"`
	Chapters            []AnalyticsChapter      `json:"chapters"`
	CameraMode          string                  `json:"camera_mode"`
	CameraActiveSeconds float64                 `json:"camera_active_seconds"`
}

func (s *SessionEvaluationService) studyAnalytics() *StudySessionAnalyticsService {
	return NewStudySessionAnalyticsService(s.db, s.studyAssist, nil, nil)
}

// studyEvidence loads the stored evidence of one learner in one lesson/room. A read failure is logged and yields nil:
// the evaluation still runs on its telemetry.
func (s *SessionEvaluationService) studyEvidence(ctx context.Context, scope StudyScope, student uuid.UUID) *StudyEvidence {
	sc, err := scopeFromStudy(scope)
	if err != nil {
		return nil
	}
	a, err := s.studyAnalytics().loadAnalytics(ctx, scope, sc, student)
	if err != nil {
		log.Printf("[SessionEvaluation] study evidence for %s %s: %v", sc.Type, sc.ID, err)
		return nil
	}
	ev := &StudyEvidence{AttentionBins: a.AttentionBins, QuizInterventions: a.QuizInterventions, Chapters: a.Chapters, CameraMode: "off"}
	for _, b := range a.AttentionBins {
		if b.CameraMode == "on" {
			ev.CameraMode = "on"
			ev.CameraActiveSeconds += attentionBinSeconds
		}
	}
	return ev
}

// archiveStudyContext stores the transcript and chapters of the scope in Postgres when its session ends.
func (s *SessionEvaluationService) archiveStudyContext(ctx context.Context, scope StudyScope, user uuid.UUID) {
	if s.studyAssist == nil {
		return
	}
	if _, _, err := s.studyAnalytics().ArchiveContext(ctx, scope, user); err != nil {
		log.Printf("[SessionEvaluation] archive study context: %v", err)
	}
}
