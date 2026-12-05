package service

// Attention, intervention-quiz and chapter evidence merged into the session-evaluation payload (bundle.session of the
// harness flow `session-evaluation`), and the end-of-session archive of the lecture context. Both hang off the existing
// session-end triggers of SessionEvaluationService.

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
)

// StudyEvidence is flattened into sessionEvalPromptPayload. It is always present so the coach can tell "no attention
// data" (empty bins, camera off) apart from a payload that predates these fields: camera_mode is "off" and
// camera_active_seconds 0 unless the camera produced gaze data (the coach's gaze gate reads both).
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
		ev.CameraActiveSeconds += cameraSeconds(b)
	}
	if ev.CameraActiveSeconds > 0 {
		ev.CameraMode = "on"
	}
	return ev
}

// archiveStudyContext closes the lecture's last chapter, then stores the transcript and chapters of the scope in Postgres
// when its session ends. It runs on its own timeout so a slow chapter summary cannot starve the evaluation that follows.
func (s *SessionEvaluationService) archiveStudyContext(scope StudyScope, user uuid.UUID) {
	if s.studyAssist == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := s.studyAssist.FinalizeLectureChapters(ctx, scope); err != nil {
		log.Printf("[SessionEvaluation] finalize lecture chapters: %v", err)
	}
	if _, _, err := s.studyAnalytics().ArchiveContext(ctx, scope, user); err != nil {
		log.Printf("[SessionEvaluation] archive study context: %v", err)
	}
}
