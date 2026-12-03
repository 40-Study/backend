package service

// Fixture for the intervention / analytics / evidence tests: real Postgres, miniredis for the live lecture
// context, a controllable clock, and a fake harness at the HTTP boundary.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type interventionWorld struct {
	*learningWorld
	svc    *StudySessionAnalyticsService
	study  *StudyAssistService
	mr     *miniredis.Miniredis
	lesson model.Lesson
	scope  StudyScope
	clock  time.Time
}

var interventionBase = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

func newInterventionWorld(t *testing.T) *interventionWorld {
	t.Helper()
	w := &interventionWorld{learningWorld: newLearningWorld(t), clock: interventionBase}
	w.link(true, false)
	_, w.lesson, _ = w.courseLessons(w.teacher, "published", false, true)
	w.scope = StudyScope{LessonID: w.lesson.ID.String()}
	w.study, w.mr = studyTestService(t)
	access := func(ctx context.Context, scope StudyScope, user uuid.UUID, admin, _ bool) (bool, error) {
		if scope.SessionID != "" { // live: the host is the teacher, enrolled students are members
			id, _ := uuid.Parse(scope.SessionID)
			var live model.LivestreamSession
			if err := w.db.First(&live, "id = ?", id).Error; err != nil {
				return false, err
			}
			if live.HostID == user {
				return true, nil
			}
			var n int64
			w.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", user, live.ClassID).Count(&n)
			if n == 0 {
				return false, ErrNotSessionMember
			}
			return false, nil
		}
		id, _ := uuid.Parse(scope.LessonID)
		return w.ls.AuthorizeStudyLesson(ctx, id, user, admin)
	}
	w.svc = NewStudySessionAnalyticsService(w.db, w.study, access, repository.NewParentStudentRepository(w.db))
	w.svc.now = func() time.Time { return w.clock }
	return w
}

func (w *interventionWorld) advance(d time.Duration) { w.clock = w.clock.Add(d) }

// seedLecture stores a lecture context in Redis for the learner's scope: one 25s segment per `step` seconds in [from, to).
func (w *interventionWorld) seedLecture(user uuid.UUID, scope StudyScope, from, to, step int, chapters []archivedChapter) {
	w.t.Helper()
	var segs []archivedSegment
	for s := from; s < to; s += step {
		segs = append(segs, archivedSegment{Start: float64(s), End: float64(s + 25), Text: fmt.Sprintf("Đệ quy đoạn %d: hàm tự gọi lại chính nó.", s), SpeakerRole: "teacher", SpeakerName: "Thầy A"})
	}
	key, err := StudyScopeKey(scope, user)
	if err != nil {
		w.t.Fatal(err)
	}
	raw, _ := json.Marshal(archivedContext{Segments: segs, Materials: "Slide đệ quy"})
	if err = w.study.rdb.Set(context.Background(), studyContextKey(key), raw, time.Hour).Err(); err != nil {
		w.t.Fatal(err)
	}
	for _, c := range chapters { // chapters sit in their own hash, field = index
		rawChapter, _ := json.Marshal(c)
		w.study.rdb.HSet(context.Background(), studyContextKey(key)+":chapters", fmt.Sprint(c.Index), rawChapter)
	}
}

// quizReplyBody builds a distraction-quiz harness result with n valid questions inside [ws, ws+240].
func quizReplyBody(n int, ws float64) map[string]interface{} {
	qs := make([]map[string]interface{}, n)
	for i := range qs {
		qs[i] = map[string]interface{}{
			"question": fmt.Sprintf("Câu %d: đệ quy cần điều kiện nào?", i+1), "options": []string{"Điều kiện dừng", "Vòng for", "Biến toàn cục", "Con trỏ"},
			"correct_answer": 0, "explanation": "Cần base case để dừng.", "concept_tag": fmt.Sprintf("khái niệm %d", i+1),
			"source_start": ws + float64(i*20), "source_end": ws + float64(i*20) + 15,
		}
	}
	return map[string]interface{}{"is_teachable": true, "questions": qs}
}

// harnessCalls wraps a reply so a test can count how many times the flow was called.
func harnessCalls(calls *atomic.Int32, reply func(http.ResponseWriter)) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		calls.Add(1)
		reply(w)
	}
}

func (w *interventionWorld) trigger(user uuid.UUID, sec float64) (*InterventionQuizSet, error) {
	return w.svc.TriggerIntervention(context.Background(), user, false,
		InterventionTriggerRequest{StudyScope: w.scope, TriggerSec: sec, Reason: "distracted"})
}

// issue seeds the lecture, runs a fake harness returning n questions and triggers at 600s.
func (w *interventionWorld) issue(n int) *InterventionQuizSet {
	w.t.Helper()
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, nil)
	startHarness(w.t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: jsonReply(quizReplyBody(n, 320))})
	set, err := w.trigger(w.child.ID, 600)
	if err != nil || set == nil {
		w.t.Fatalf("trigger: set=%v err=%v", set, err)
	}
	return set
}

func (w *interventionWorld) bin(user uuid.UUID, start float64, focus float64, camera bool) StudyAttentionBin {
	b := StudyAttentionBin{BinStartSec: start, OnTabSeconds: 28, InteractionCount: 3, FocusScore: focus, State: model.AttentionStateFocused, CameraMode: "off", CalibrationQuality: "none"}
	if camera {
		b.GazeAlignedSeconds, b.LookAwaySeconds, b.CameraMode, b.CalibrationQuality = 20, 10, "on", "initial"
	}
	return b
}

func (w *interventionWorld) record(user uuid.UUID, b StudyAttentionBin) {
	w.t.Helper()
	if err := w.svc.RecordAttentionBin(context.Background(), user.String(), w.scope, b); err != nil {
		w.t.Fatalf("record bin: %v", err)
	}
}

// liveScope creates a class (child enrolled) with a live room hosted by the teacher and switches the world to it.
func (w *interventionWorld) liveScope() model.LivestreamSession {
	w.t.Helper()
	cls := w.class("Lớp live", "active", nil)
	live := model.LivestreamSession{Title: "Buổi live đệ quy", HostID: w.teacher.ID, ClassID: cls.ID, RoomName: "room-" + uuid.NewString()}
	w.must(w.db.Create(&live).Error)
	w.scope = StudyScope{SessionID: live.ID.String()}
	return live
}
