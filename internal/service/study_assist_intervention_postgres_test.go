package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/config"
	"study.com/v1/internal/model"
)

func TestIntervention_TriggerIssuesSetWithTTLAndHidesAnswerKey(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 0, 700, 30, nil) // 700s lecture, trigger at 600 -> window [300, 600]
	f := startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: jsonReply(quizReplyBody(2, 320))})
	set, err := w.trigger(w.child.ID, 600)
	if err != nil || set == nil {
		t.Fatalf("trigger: %v %v", set, err)
	}
	if len(set.Questions) != 2 || set.Deadline.Sub(set.IssuedAt) != 120*time.Second || set.WindowStart != 300 || set.WindowEnd != 600 {
		t.Fatalf("unexpected set: %+v", set)
	}
	raw, _ := json.Marshal(set)
	for _, leak := range []string{"correct_answer", "explanation", "Cần base case"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("answer key leaked before submit: %s in %s", leak, raw)
		}
	}
	if set.Questions[0].ConceptTag == "" || set.Questions[0].SourceStart < 300 || set.Questions[0].SourceEnd > 600 {
		t.Fatalf("question lacks concept tag or window source: %+v", set.Questions[0])
	}
	var row model.SessionQuizIntervention
	if err = w.db.First(&row, "id = ?", set.ID).Error; err != nil || row.Status != model.InterventionStatusOpen || !strings.Contains(string(row.Questions), "correct_answer") {
		t.Fatalf("stored row must keep the key server side: %v %+v", err, row)
	}
	payload, _ := f.payloads[studyFlowDistractionQuiz]["payload"].(map[string]interface{})
	segs, _ := payload["segments"].([]interface{})
	if payload["window_start"] != float64(300) || payload["window_end"] != float64(600) || payload["max_count"] != float64(3) || payload["materials"] != "Slide đệ quy" || len(segs) == 0 {
		t.Fatalf("harness payload does not follow the contract: %v", payload)
	}
	for _, s := range segs {
		seg := s.(map[string]interface{})
		if seg["start"].(float64) < 300 || seg["end"].(float64) > 600 || seg["speaker_role"] != "teacher" {
			t.Fatalf("segment outside window or without speaker: %v", seg)
		}
	}
}

func TestIntervention_QuestionCountIsOneToThree(t *testing.T) {
	for n, want := range map[int]int{1: 1, 3: 3, 5: 3} {
		w := newInterventionWorld(t)
		if got := len(w.issue(n).Questions); got != want {
			t.Fatalf("harness returned %d questions, want %d got %d", n, want, got)
		}
	}
}

func TestIntervention_NotTeachableOrEmptyReturnsNoQuizAndSkipsRepeatCalls(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, nil)
	var calls atomic.Int32
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: harnessCalls(&calls,
		jsonReply(map[string]interface{}{"is_teachable": false, "questions": []interface{}{}}))})
	for i := 0; i < 2; i++ {
		if set, err := w.trigger(w.child.ID, 600); set != nil || err != nil {
			t.Fatalf("not teachable must be 204 (nil,nil): %v %v", set, err)
		}
	}
	var n int64
	w.db.Model(&model.SessionQuizIntervention{}).Count(&n)
	if n != 0 || calls.Load() != 1 {
		t.Fatalf("no row expected and the second trigger must not call the harness again: rows=%d calls=%d", n, calls.Load())
	}
}

func TestIntervention_NoTranscriptInWindowReturnsNoQuiz(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 900, 1200, 30, nil) // nothing in [300, 600]
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: jsonReply(quizReplyBody(1, 320))})
	if set, err := w.trigger(w.child.ID, 600); set != nil || err != nil {
		t.Fatalf("empty window: %v %v", set, err)
	}
}

func TestIntervention_CooldownFiveMinutes(t *testing.T) {
	w := newInterventionWorld(t)
	set := w.issue(1)
	if _, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID}); err != nil {
		t.Fatal(err)
	}
	w.advance(4*time.Minute + 59*time.Second)
	if next, err := w.trigger(w.child.ID, 600); next != nil || err != nil {
		t.Fatalf("inside the 5-minute cooldown must be 204: %v %v", next, err)
	}
	w.advance(2 * time.Second)
	if next, err := w.trigger(w.child.ID, 600); next == nil || err != nil {
		t.Fatalf("after the cooldown a new set is issued: %v %v", next, err)
	}
}

func TestIntervention_ExamModeNeverInterrupts(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, nil)
	var calls atomic.Int32
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: harnessCalls(&calls, jsonReply(quizReplyBody(1, 320)))})
	quiz := model.Quiz{Title: "Kiểm tra giữa kỳ"}
	w.must(w.db.Create(&quiz).Error)
	attempt := model.QuizAttempt{UserID: w.child.ID, QuizID: quiz.ID, Mode: "official", StartedAt: w.clock.Add(-10 * time.Minute)}
	w.must(w.db.Create(&attempt).Error)
	if set, err := w.trigger(w.child.ID, 600); set != nil || err != nil || calls.Load() != 0 {
		t.Fatalf("exam in progress must give 204 without calling AI: %v %v calls=%d", set, err, calls.Load())
	}
	// A finished attempt (or a practice attempt) is not exam mode.
	w.must(w.db.Model(&attempt).Update("completed_at", w.clock).Error)
	if set, err := w.trigger(w.child.ID, 600); set == nil || err != nil {
		t.Fatalf("finished exam must allow the quiz: %v %v", set, err)
	}
}

func TestIntervention_OpenSetConflictsAndExpiredSetIsFinalized(t *testing.T) {
	w := newInterventionWorld(t)
	set := w.issue(2)
	_, err := w.trigger(w.child.ID, 600)
	wantKnown(t, err, 409, "STUDY_QUIZ_OPEN")

	// The learner closed the tab: after deadline + grace the set is closed as timed out (all wrong), not left blocking.
	w.advance(120*time.Second + interventionGrace + time.Second)
	if next, err := w.trigger(w.child.ID, 600); next != nil || err != nil {
		t.Fatalf("cooldown still applies after the dead set is closed: %v %v", next, err)
	}
	var row model.SessionQuizIntervention
	w.must(w.db.First(&row, "id = ?", set.ID).Error)
	if row.Status != model.InterventionStatusSubmitted || !row.TimedOut || row.Correct != 0 || row.Total != 2 {
		t.Fatalf("expired set not finalized as timed out: %+v", row)
	}
}

func TestIntervention_TeacherAndBadInputGetNoQuizOrValidationError(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.teacher.ID, w.scope, 300, 600, 30, nil)
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: jsonReply(quizReplyBody(1, 320))})
	if set, err := w.trigger(w.teacher.ID, 600); set != nil || err != nil {
		t.Fatalf("teachers are not quizzed: %v %v", set, err)
	}
	for _, sec := range []float64{0, -5, 90000} {
		_, err := w.trigger(w.child.ID, sec)
		wantKnown(t, err, 400, "ERR_VALIDATION")
	}
	_, err := w.svc.TriggerIntervention(context.Background(), w.child.ID, false, InterventionTriggerRequest{TriggerSec: 600})
	wantKnown(t, err, 400, "ERR_VALIDATION")
	// A learner outside the course is refused by the shared access check.
	if _, err = w.trigger(w.other.ID, 600); err == nil {
		t.Fatal("a non-enrolled user must not get a quiz")
	}
}

func TestIntervention_FallsBackToViettelWhenHarnessOffOrRejected(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, nil)
	restore := aiharness.SetDefault(aiharness.Config{}) // harness off
	defer restore()
	if _, err := w.trigger(w.child.ID, 600); err != ErrAIUnavailable {
		t.Fatalf("harness off and no Viettel configured: want ErrAIUnavailable, got %v", err)
	}
	content, _ := json.Marshal(quizReplyBody(2, 320))
	var gotAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		gotAuth.Store(r.Header.Get("Authorization"))
		_ = json.NewEncoder(rw).Encode(map[string]interface{}{"choices": []interface{}{map[string]interface{}{
			"message": map[string]string{"content": string(content)}, "finish_reason": "stop"}}})
	}))
	defer srv.Close()
	w.study.llm = NewOpenDesignService(&config.Config{ViettelAIBaseURL: srv.URL + "/v1", ViettelAIAPIKey: "k", ViettelAIModel: "m"})
	set, err := w.trigger(w.child.ID, 600)
	if err != nil || set == nil || len(set.Questions) != 2 || gotAuth.Load() != "Bearer k" {
		t.Fatalf("Viettel fallback: %v %v", set, err)
	}

	// Harness on but its source falls outside the window: rejected, falls back to Viettel (which here is valid).
	w2 := newInterventionWorld(t)
	w2.seedLecture(w2.child.ID, w2.scope, 300, 600, 30, nil)
	bad := quizReplyBody(1, 320)
	bad["questions"].([]map[string]interface{})[0]["source_end"] = 650.0
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: jsonReply(bad)})
	w2.study.llm = w.study.llm
	set, err = w2.trigger(w2.child.ID, 600)
	if err != nil || set == nil {
		t.Fatalf("out-of-window harness output must fall back: %v %v", set, err)
	}
	// And with no fallback configured the bad output is an AI failure, never a quiz.
	w3 := newInterventionWorld(t)
	w3.seedLecture(w3.child.ID, w3.scope, 300, 600, 30, nil)
	if set, err = w3.trigger(w3.child.ID, 600); set != nil || err != ErrAIUnavailable {
		t.Fatalf("want ErrAIUnavailable: %v %v", set, err)
	}
}

func TestIntervention_SubmitGradesWholeSetAndRevealsKey(t *testing.T) {
	w := newInterventionWorld(t)
	set := w.issue(3)
	ids := []string{set.Questions[0].ID, set.Questions[1].ID, set.Questions[2].ID}
	one, wrong := 0, 2
	// Q1 right, Q2 wrong, Q3 left out -> 1/3, missing counts as wrong.
	res, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID,
		Answers: []InterventionAnswer{{QuestionID: ids[0], Choice: &one}, {QuestionID: ids[1], Choice: &wrong}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Correct != 1 || res.Total != 3 || res.TimedOut || len(res.Results) != 3 {
		t.Fatalf("grade: %+v", res)
	}
	r := res.Results
	if !r[0].IsCorrect || r[1].IsCorrect || r[2].IsCorrect || r[2].Choice != nil || r[1].CorrectAnswer != 0 || r[1].Explanation == "" || r[1].ConceptTag == "" || r[1].SourceEnd == 0 {
		t.Fatalf("results: %+v", r)
	}
	// Idempotent: a second submit (even with different answers) returns the stored grade.
	again, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID,
		Answers: []InterventionAnswer{{QuestionID: ids[2], Choice: &one}}})
	if err != nil || again.Correct != 1 {
		t.Fatalf("resubmit must keep the first grade: %+v %v", again, err)
	}
	var row model.SessionQuizIntervention
	w.must(w.db.First(&row, "id = ?", set.ID).Error)
	if row.Status != model.InterventionStatusSubmitted || row.SubmittedAt == nil || !strings.Contains(string(row.WeakConcepts), "khái niệm 2") || !strings.Contains(string(row.WeakConcepts), "khái niệm 3") {
		t.Fatalf("stored grade: %+v", row)
	}
}

func TestIntervention_SubmitTimeoutCountsMissingAsWrong(t *testing.T) {
	w := newInterventionWorld(t)
	set := w.issue(2)
	zero := 0
	w.advance(121 * time.Second) // within the clock-skew tolerance of the deadline: still not timed out
	res, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID,
		Answers: []InterventionAnswer{{QuestionID: set.Questions[0].ID, Choice: &zero}}})
	if err != nil || res.TimedOut || res.Correct != 1 {
		t.Fatalf("submit just after the deadline: %+v %v", res, err)
	}

	w2 := newInterventionWorld(t)
	set2 := w2.issue(2)
	w2.advance(130 * time.Second)
	res, err = w2.svc.SubmitIntervention(context.Background(), w2.child.ID, InterventionSubmitRequest{QuizSetID: set2.ID,
		Answers: []InterventionAnswer{{QuestionID: set2.Questions[0].ID, Choice: &zero}}})
	if err != nil || !res.TimedOut || res.Correct != 1 || res.Total != 2 || res.Results[1].IsCorrect {
		t.Fatalf("late auto-submit: %+v %v", res, err)
	}
	var row model.SessionQuizIntervention
	w2.must(w2.db.First(&row, "id = ?", set2.ID).Error)
	if row.ResponseSeconds != 120 || !row.TimedOut {
		t.Fatalf("response seconds are capped at the 2-minute window: %+v", row)
	}
}

func TestIntervention_SubmitRejectsUnknownQuestionBadChoiceAndForeignSet(t *testing.T) {
	w := newInterventionWorld(t)
	set := w.issue(1)
	bad, ok := 7, 0
	_, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID, Answers: []InterventionAnswer{{QuestionID: set.Questions[0].ID, Choice: &bad}}})
	wantKnown(t, err, 400, "ERR_VALIDATION")
	_, err = w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID, Answers: []InterventionAnswer{{QuestionID: uuid.NewString(), Choice: &ok}}})
	wantKnown(t, err, 400, "ERR_VALIDATION")
	_, err = w.svc.SubmitIntervention(context.Background(), w.other.ID, InterventionSubmitRequest{QuizSetID: set.ID})
	wantKnown(t, err, 404, "")
	_, err = w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: "nope"})
	wantKnown(t, err, 400, "ERR_VALIDATION")
	_, err = w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: uuid.NewString()})
	wantKnown(t, err, 404, "")
}

func TestIntervention_TwoMinutesStartAfterSlowGeneration(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, nil)
	reply := jsonReply(quizReplyBody(1, 320))
	// The fake harness takes 45 s of (fake) time to answer.
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: func(rw http.ResponseWriter) {
		w.advance(45 * time.Second)
		reply(rw)
	}})
	started := w.clock
	set, err := w.trigger(w.child.ID, 600)
	if err != nil || set == nil {
		t.Fatalf("trigger: %v %v", set, err)
	}
	if !set.IssuedAt.Equal(started.Add(45*time.Second)) || set.Deadline.Sub(set.IssuedAt) != 120*time.Second {
		t.Fatalf("the 2 minutes must start after generation: issued=%v deadline=%v started=%v", set.IssuedAt, set.Deadline, started)
	}
	// A submit right at 0 (inside the network grace) is not late; well after it is.
	w.advance(120*time.Second + 4*time.Second)
	res, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID})
	if err != nil || res.TimedOut {
		t.Fatalf("submit within the grace after the deadline: %+v %v", res, err)
	}
}
