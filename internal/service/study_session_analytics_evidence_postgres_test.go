package service

// The session-evaluation integration: the existing end-of-session evaluation (UC-G8) must hand the harness flow
// `session-evaluation` the attention bins, quiz interventions, chapters and camera mode, and archive the lecture context
// when the session ends. Real Postgres, a fake harness at the HTTP boundary.

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const evalReportJSON = `{"headline":"Con tập trung tốt","summary":"Con ở màn hình phần lớn buổi học.","strengths":["Ở lại màn hình"],"parent_action_items":["Ôn lại đệ quy"]}`

func evalReply(content string) func(http.ResponseWriter) {
	return jsonReply(map[string]string{"content": content, "model": "coach-model"})
}

// evaluator builds the real SessionEvaluationService (the harness flag is read from the fake harness started by the test).
func (w *interventionWorld) evaluator() *SessionEvaluationService {
	notice := NewParentActivityNotifier(repository.NewParentStudentRepository(w.db), repository.NewUserRepository(w.db), &evalNotifSpy{})
	return NewSessionEvaluationService(w.db, &config.Config{}, w.study.rdb, repository.NewLearningSessionRepository(w.db), w.ls, nil, w.learningWorld.parentChildWorld.svc, notice)
}

// endedVideoSession creates a finished video session of the child on the world's lesson.
func (w *interventionWorld) endedVideoSession() model.LearningSession {
	w.t.Helper()
	started, ended := w.clock.Add(-8*time.Minute), w.clock.Add(-time.Minute)
	score, label := 88, model.LearningLabelEffective
	sess := model.LearningSession{UserID: w.child.ID, LessonID: w.lesson.ID, ClientStartedAt: started, CreatedAt: started, EndedAt: &ended,
		FocusScore: &score, Label: &label, ActiveSeconds: 400, EventCount: 1}
	w.must(w.db.Create(&sess).Error)
	w.must(w.db.Create(&model.LearningSessionEvent{SessionID: sess.ID, EventType: model.LearningEventPlay, AtMs: 0, PositionSeconds: floatPtr(0), Rate: floatPtr(1)}).Error)
	return sess
}

func (w *interventionWorld) seedFinishedSession() {
	w.t.Helper()
	w.record(w.child.ID, w.bin(w.child.ID, 0, 90, true))
	w.record(w.child.ID, w.bin(w.child.ID, 30, 60, false))
	set := w.issue(2)
	zero := 0
	w.advance(30 * time.Second)
	if _, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID,
		Answers: []InterventionAnswer{{QuestionID: set.Questions[0].ID, Choice: &zero}}}); err != nil {
		w.t.Fatal(err)
	}
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, []archivedChapter{{Index: 0, Start: 0, End: 300, Title: "Mở đầu", KeyPoints: []string{"a", "b", "c"}, Concepts: []string{"đệ quy"}}})
}

func sessionBundle(t *testing.T, f *fakeHarness) map[string]interface{} {
	t.Helper()
	body, ok := f.payloads[harnessFlowSessionEval]
	if !ok {
		t.Fatal("the harness flow session-evaluation was not called")
	}
	payload, _ := body["payload"].(map[string]interface{})
	session, _ := payload["session"].(map[string]interface{})
	if session == nil {
		t.Fatalf("no bundle.session in %v", body)
	}
	return session
}

func TestSessionEvaluation_VideoBundleCarriesAttentionQuizChaptersAndCamera(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedFinishedSession()
	f := startHarness(t, studyFlowDistractionQuiz+","+harnessFlowSessionEval, map[string]func(http.ResponseWriter){
		harnessFlowSessionEval: evalReply(evalReportJSON)})
	sess := w.endedVideoSession()
	eval, err := w.evaluator().EvaluateVideoSession(context.Background(), sess.ID, false, false)
	if err != nil || eval == nil {
		t.Fatalf("evaluate: %v", err)
	}
	session := sessionBundle(t, f)
	// Existing telemetry is untouched...
	if session["source_type"] != "video" || session["session_title"] != w.lesson.Title {
		t.Fatalf("telemetry fields changed: %v", session)
	}
	// ...and the new evidence rides along in bundle.session.
	bins, _ := session["attention_bins"].([]interface{})
	qis, _ := session["quiz_interventions"].([]interface{})
	chapters, _ := session["chapters"].([]interface{})
	if len(bins) != 2 || len(qis) != 1 || len(chapters) != 1 || session["camera_mode"] != "on" || session["camera_active_seconds"] != float64(30) {
		t.Fatalf("evidence: bins=%d qis=%d chapters=%d camera=%v/%v", len(bins), len(qis), len(chapters), session["camera_mode"], session["camera_active_seconds"])
	}
	bin0 := bins[0].(map[string]interface{})
	for _, k := range []string{"bin_start_sec", "on_tab_seconds", "gaze_aligned_seconds", "focus_score", "state", "camera_mode", "calibration_quality"} {
		if _, ok := bin0[k]; !ok {
			t.Fatalf("attention bin lacks %q: %v", k, bin0)
		}
	}
	qi := qis[0].(map[string]interface{})
	for _, k := range []string{"trigger_sec", "reason", "correct", "total", "response_seconds", "timed_out", "post_quiz_recovery_score", "weak_concepts", "questions"} {
		if _, ok := qi[k]; !ok {
			t.Fatalf("quiz intervention lacks %q: %v", k, qi)
		}
	}
	if qi["correct"] != float64(1) || qi["total"] != float64(2) {
		t.Fatalf("quiz result: %v", qi)
	}
	if eval.EvaluationSource != model.EvaluationSourceAILLM {
		t.Fatalf("the harness report must be stored: %s", eval.EvaluationSource)
	}
}

func TestSessionEvaluation_NoAttentionDataMeansEmptyEvidenceAndCameraOff(t *testing.T) {
	w := newInterventionWorld(t)
	f := startHarness(t, harnessFlowSessionEval, map[string]func(http.ResponseWriter){harnessFlowSessionEval: evalReply(evalReportJSON)})
	sess := w.endedVideoSession()
	if _, err := w.evaluator().EvaluateVideoSession(context.Background(), sess.ID, false, false); err != nil {
		t.Fatal(err)
	}
	session := sessionBundle(t, f)
	bins, ok := session["attention_bins"].([]interface{})
	if !ok || len(bins) != 0 || session["camera_mode"] != "off" || session["camera_active_seconds"] != float64(0) {
		t.Fatalf("without data the coach must see empty evidence and camera off: %v", session)
	}
}

func TestSessionEnd_VideoHookArchivesLectureContext(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedFinishedSession()
	startHarness(t, harnessFlowSessionEval, map[string]func(http.ResponseWriter){harnessFlowSessionEval: evalReply(evalReportJSON)})
	sess := w.endedVideoSession()
	w.evaluator().TriggerVideoSessionAsync(sess.ID)
	waitForStudyCondition(t, func() bool {
		var n int64
		w.db.Model(&model.SessionTranscriptChunk{}).Where("scope_type = ? AND scope_id = ?", model.StudyScopeVOD, w.lesson.ID).Count(&n)
		return n == 10
	})
	var chunk model.SessionTranscriptChunk
	w.must(w.db.Order("seq").First(&chunk, "scope_id = ?", w.lesson.ID).Error)
	if chunk.SpeakerRole != "teacher" || chunk.SpeakerName != "Thầy A" || chunk.StartSec != 300 {
		t.Fatalf("archived chunk keeps timestamps and speaker: %+v", chunk)
	}
	var chapter model.SessionChapterSummary
	w.must(w.db.First(&chapter, "scope_id = ?", w.lesson.ID).Error)
	if chapter.Title != "Mở đầu" || chapter.ChapterIndex != 0 {
		t.Fatalf("archived chapter: %+v", chapter)
	}
}

func TestSessionEnd_LiveHookArchivesLectureContext(t *testing.T) {
	w := newInterventionWorld(t)
	live := w.liveScope()
	w.seedLecture(uuid.Nil, w.scope, 0, 300, 30, []archivedChapter{{Index: 0, Start: 0, End: 300, Title: "Live 1"}})
	startHarness(t, harnessFlowSessionEval, map[string]func(http.ResponseWriter){harnessFlowSessionEval: evalReply(evalReportJSON)})
	eval := w.evaluator()
	eval.TriggerLiveSessionAsync(live.ID)
	waitForStudyCondition(t, func() bool {
		var n int64
		w.db.Model(&model.SessionChapterSummary{}).Where("scope_type = ? AND scope_id = ?", model.StudyScopeLive, live.ID).Count(&n)
		return n == 1
	})
	var chunks int64
	w.db.Model(&model.SessionTranscriptChunk{}).Where("scope_type = ? AND scope_id = ?", model.StudyScopeLive, live.ID).Count(&chunks)
	if chunks != 10 {
		t.Fatalf("live transcript chunks: %d", chunks)
	}
}

func TestArchiveContext_ReplacesOnlyWhenTheContextChanged(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 0, 300, 30, nil)
	ctx := context.Background()
	chunks, _, err := w.svc.ArchiveContext(ctx, w.scope, w.child.ID)
	if err != nil || chunks != 10 {
		t.Fatalf("first archive: %d %v", chunks, err)
	}
	if chunks, _, err = w.svc.ArchiveContext(ctx, w.scope, w.child.ID); err != nil || chunks != 0 {
		t.Fatalf("an unchanged context must not be rewritten for every learner who ends: %d %v", chunks, err)
	}
	// A new chapter changes the version: the archive is replaced, not appended to.
	w.seedLecture(w.child.ID, w.scope, 0, 300, 30, []archivedChapter{{Index: 0, Start: 0, End: 300, Title: "Mở đầu"}})
	chunks, chapters, err := w.svc.ArchiveContext(ctx, w.scope, w.child.ID)
	var total int64
	w.db.Model(&model.SessionTranscriptChunk{}).Where("scope_id = ?", w.lesson.ID).Count(&total)
	if err != nil || chunks != 10 || chapters != 1 || total != 10 {
		t.Fatalf("second archive: chunks=%d chapters=%d total=%d err=%v", chunks, chapters, total, err)
	}
	// An expired Redis context keeps the stored copy.
	w.mr.FlushAll()
	if chunks, _, err = w.svc.ArchiveContext(ctx, w.scope, w.child.ID); err != nil || chunks != 0 {
		t.Fatalf("expired context: %d %v", chunks, err)
	}
	w.db.Model(&model.SessionTranscriptChunk{}).Where("scope_id = ?", w.lesson.ID).Count(&total)
	if total != 10 {
		t.Fatalf("the stored archive must survive an expired context: %d", total)
	}
}

func waitForStudyCondition(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}
