package service

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestAnalytics_RecordAttentionBinIsIdempotentAndValidates(t *testing.T) {
	w := newInterventionWorld(t)
	w.record(w.child.ID, w.bin(w.child.ID, 60, 80, true))
	again := w.bin(w.child.ID, 60, 40, true) // same (user, scope, bin) retried with a corrected value
	again.State = model.AttentionStateDrifting
	w.record(w.child.ID, again)
	w.record(w.child.ID, w.bin(w.child.ID, 90, 70, false))
	var bins []model.SessionAttentionBin
	w.must(w.db.Order("bin_start_sec").Find(&bins).Error)
	if len(bins) != 2 || bins[0].FocusScore != 40 || bins[0].State != model.AttentionStateDrifting || bins[0].GazeAlignedSeconds == nil {
		t.Fatalf("the retried bin must overwrite, not double count: %+v", bins)
	}
	if bins[1].GazeAlignedSeconds != nil {
		t.Fatalf("camera off must never store a gaze value: %+v", bins[1])
	}
	// A bin that starts mid-slot lands on its 30-second slot.
	w.record(w.child.ID, w.bin(w.child.ID, 125, 70, false))
	var n int64
	w.db.Model(&model.SessionAttentionBin{}).Where("bin_start_sec = 120").Count(&n)
	if n != 1 {
		t.Fatalf("bin_start_sec 125 must round down to 120")
	}
	camOff := w.bin(w.child.ID, 150, 50, false)
	camOff.GazeAlignedSeconds = 25
	w.record(w.child.ID, camOff)
	var gaze *float64
	w.db.Model(&model.SessionAttentionBin{}).Where("bin_start_sec = 150").Select("gaze_aligned_seconds").Scan(&gaze)
	if gaze != nil {
		t.Fatal("gaze sent with the camera off must be dropped")
	}
	for _, mutate := range map[string]func(*StudyAttentionBin){
		"negative start": func(b *StudyAttentionBin) { b.BinStartSec = -1 },
		"focus over 100": func(b *StudyAttentionBin) { b.FocusScore = 101 },
		"bad state":      func(b *StudyAttentionBin) { b.State = "asleep" },
		"bad camera":     func(b *StudyAttentionBin) { b.CameraMode = "maybe" },
		"bad calibr.":    func(b *StudyAttentionBin) { b.CalibrationQuality = "perfect" },
	} {
		b := w.bin(w.child.ID, 300, 50, false)
		mutate(&b)
		wantKnown(t, w.svc.RecordAttentionBin(context.Background(), w.child.ID.String(), w.scope, b), 400, "ERR_VALIDATION")
	}
	wantKnown(t, w.svc.RecordAttentionBin(context.Background(), "not-a-uuid", w.scope, w.bin(w.child.ID, 0, 50, false)), 400, "ERR_VALIDATION")
	big := w.bin(w.child.ID, 330, 50, true) // a counter beyond the 30s bin length is clamped, not rejected
	big.OnTabSeconds, big.GazeAlignedSeconds = 500, 45
	w.record(w.child.ID, big)
	var clamped model.SessionAttentionBin
	w.must(w.db.First(&clamped, "bin_start_sec = 330").Error)
	if clamped.OnTabSeconds != 30 || *clamped.GazeAlignedSeconds != 30 {
		t.Fatalf("clamp: %+v", clamped)
	}
	wantKnown(t, w.svc.RecordAttentionBin(context.Background(), w.child.ID.String(), StudyScope{}, w.bin(w.child.ID, 0, 50, false)), 400, "ERR_VALIDATION")
}

func TestAnalytics_KPIsBinsInterventionsAndChapters(t *testing.T) {
	w := newInterventionWorld(t)
	w.record(w.child.ID, w.bin(w.child.ID, 0, 90, true))
	w.record(w.child.ID, w.bin(w.child.ID, 30, 50, true))
	w.record(w.child.ID, w.bin(w.child.ID, 60, 70, false))
	set := w.issue(2)
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, []archivedChapter{{Index: 0, Start: 0, End: 300, Title: "Mở đầu", KeyPoints: []string{"a", "b", "c"}, Concepts: []string{"đệ quy"}}})
	zero := 0
	w.advance(40 * time.Second)
	if _, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID,
		Answers: []InterventionAnswer{{QuestionID: set.Questions[0].ID, Choice: &zero}}}); err != nil {
		t.Fatal(err)
	}
	a, err := w.svc.GetAnalytics(context.Background(), w.scope, w.child.ID, false, w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	k := a.KPIs
	if k.FocusScore != 70 || k.OnTabPct != round1(100*28.0/30) || k.GazeAlignedPct == nil || *k.GazeAlignedPct != round1(100*20.0/30) || k.QuizCorrect != 1 || k.QuizTotal != 2 || k.RecoveryRate != nil {
		t.Fatalf("kpis: %+v gaze=%v", k, k.GazeAlignedPct)
	}
	if len(a.AttentionBins) != 3 || len(a.QuizInterventions) != 1 || a.QuizInterventions[0].PostQuizRecoveryScore != nil {
		t.Fatalf("bins/interventions: %+v", a)
	}
	qi := a.QuizInterventions[0]
	if qi.TriggerSec != 600 || qi.Reason != "distracted" || qi.Correct != 1 || qi.Total != 2 || qi.ResponseSeconds != 40 || qi.TimedOut || len(qi.Questions) != 2 || len(qi.WeakConcepts) != 1 || qi.WeakConcepts[0] != "khái niệm 2" {
		t.Fatalf("intervention view: %+v", qi)
	}
	if len(a.Chapters) != 1 || a.Chapters[0].Title != "Mở đầu" || len(a.Chapters[0].KeyPoints) != 3 || len(a.ClassHeatmap) != 0 {
		t.Fatalf("chapters fall back to the live context; no heatmap for the learner: %+v", a)
	}
	raw, _ := json.Marshal(a)
	var shape map[string]json.RawMessage
	_ = json.Unmarshal(raw, &shape)
	for _, key := range []string{"kpis", "attention_bins", "quiz_interventions", "chapters"} {
		if _, ok := shape[key]; !ok {
			t.Fatalf("contract key %q missing: %s", key, raw)
		}
	}
}

func TestAnalytics_NoCameraMeansNoGazeKPI(t *testing.T) {
	w := newInterventionWorld(t)
	w.record(w.child.ID, w.bin(w.child.ID, 0, 80, false))
	a, err := w.svc.GetAnalytics(context.Background(), w.scope, w.child.ID, false, w.child.ID)
	if err != nil || a.KPIs.GazeAlignedPct != nil || a.KPIs.RecoveryRate != nil {
		t.Fatalf("camera off: gaze kpi must be null: %+v %v", a.KPIs, err)
	}
}

func TestAnalytics_RecoveryScoreIsLazyAndMeasuresTheTwoMinutesAfterSubmit(t *testing.T) {
	w := newInterventionWorld(t)
	set := w.issue(1)
	w.advance(30 * time.Second)
	if _, err := w.svc.SubmitIntervention(context.Background(), w.child.ID, InterventionSubmitRequest{QuizSetID: set.ID}); err != nil {
		t.Fatal(err)
	}
	w.record(w.child.ID, w.bin(w.child.ID, 0, 10, false)) // arrives right at submit time: not in the window (not after submit)
	w.advance(time.Second)
	w.record(w.child.ID, w.bin(w.child.ID, 30, 60, false))
	w.advance(40 * time.Second)
	w.record(w.child.ID, w.bin(w.child.ID, 60, 80, false))
	w.advance(60 * time.Second) // 101s after submit: window still open
	a, err := w.svc.GetAnalytics(context.Background(), w.scope, w.child.ID, false, w.child.ID)
	if err != nil || a.QuizInterventions[0].PostQuizRecoveryScore != nil || a.KPIs.RecoveryRate != nil {
		t.Fatalf("recovery must not be computed before the 2 minutes elapse: %+v %v", a.QuizInterventions, err)
	}
	w.advance(60 * time.Second) // 161s after submit: window closed
	w.record(w.child.ID, w.bin(w.child.ID, 90, 5, false))
	a, err = w.svc.GetAnalytics(context.Background(), w.scope, w.child.ID, false, w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	score := a.QuizInterventions[0].PostQuizRecoveryScore
	if score == nil || *score != 70 { // (60 + 80) / 2; the late bin (after the window) and the pre-submit bin are excluded
		t.Fatalf("recovery score: %v", score)
	}
	if a.KPIs.RecoveryRate == nil || *a.KPIs.RecoveryRate != 100 {
		t.Fatalf("recovery rate (score >= 55): %v", a.KPIs.RecoveryRate)
	}
	var stored model.SessionQuizIntervention
	w.must(w.db.First(&stored, "id = ?", set.ID).Error)
	if stored.PostQuizRecoveryScore == nil || *stored.PostQuizRecoveryScore != 70 {
		t.Fatalf("the computed score is kept: %+v", stored.PostQuizRecoveryScore)
	}
}

func TestAnalytics_AccessControl(t *testing.T) {
	w := newInterventionWorld(t)
	w.record(w.child.ID, w.bin(w.child.ID, 0, 80, false))
	other := w.parentLinkFixture.user("p2", "PARENT")
	read := func(caller, target uuid.UUID) (*SessionAnalytics, error) {
		return w.svc.GetAnalytics(context.Background(), w.scope, caller, false, target)
	}
	// Self.
	if a, err := read(w.child.ID, w.child.ID); err != nil || len(a.AttentionBins) != 1 {
		t.Fatalf("self: %v", err)
	}
	// Linked parent with can_view_progress.
	if a, err := read(w.parent.ID, w.child.ID); err != nil || len(a.AttentionBins) != 1 || len(a.ClassHeatmap) != 0 {
		t.Fatalf("parent: %v", err)
	}
	// Unlinked parent, other student, student not in the course reading themself.
	_, err := read(other.ID, w.child.ID)
	wantKnown(t, err, 403, "ERR_CHILD_NOT_LINKED")
	_, err = read(w.other.ID, w.child.ID)
	wantKnown(t, err, 403, "ERR_CHILD_NOT_LINKED")
	if _, err = read(w.other.ID, w.other.ID); err == nil {
		t.Fatal("a learner outside the course must not read analytics even for themself")
	}
	// A link without can_view_progress.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Update("can_view_progress", false).Error)
	_, err = read(w.parent.ID, w.child.ID)
	wantKnown(t, err, 403, "ERR_CHILD_PERMISSION_DENIED")
	// A revoked link.
	w.must(w.db.Model(&model.ParentStudentRelation{}).Where("parent_user_id = ?", w.parent.ID).Updates(map[string]interface{}{"can_view_progress": true, "status": "revoked"}).Error)
	_, err = read(w.parent.ID, w.child.ID)
	wantKnown(t, err, 403, "ERR_CHILD_NOT_LINKED")
	// The course teacher reads any learner and gets the class heatmap; an unrelated teacher does not.
	a, err := read(w.teacher.ID, w.child.ID)
	if err != nil || len(a.AttentionBins) != 1 || len(a.ClassHeatmap) != 1 || a.ClassHeatmap[0].Learners != 1 || a.ClassHeatmap[0].AvgFocusScore != 80 {
		t.Fatalf("teacher: %+v %v", a, err)
	}
	stranger := w.parentLinkFixture.user("t2", "TEACHER")
	if _, err = read(stranger.ID, w.child.ID); err == nil {
		t.Fatal("a teacher unrelated to the course must be refused")
	}
	// A class teacher of a class running the course counts as a course/class teacher.
	classTeacher := w.parentLinkFixture.user("t3", "TEACHER")
	var course model.Course
	w.must(w.db.First(&course, "instructor_id = ?", w.teacher.ID).Error)
	cls := model.Class{Name: "Lớp A", Status: "active", CourseID: &course.ID}
	w.must(w.db.Create(&cls).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: classTeacher.ID, ClassID: cls.ID, Role: "assistant"}).Error)
	if a, err = read(classTeacher.ID, w.child.ID); err != nil || len(a.AttentionBins) != 1 {
		t.Fatalf("class teacher: %v", err)
	}
	// Admin.
	if _, err = w.svc.GetAnalytics(context.Background(), w.scope, stranger.ID, true, w.child.ID); err != nil {
		t.Fatalf("admin: %v", err)
	}
	// Bad scope / unknown lesson.
	_, err = w.svc.GetAnalytics(context.Background(), StudyScope{}, w.child.ID, false, w.child.ID)
	wantKnown(t, err, 400, "ERR_VALIDATION")
	_, err = w.svc.GetAnalytics(context.Background(), StudyScope{LessonID: uuid.NewString()}, w.teacher.ID, false, w.child.ID)
	wantKnown(t, err, 404, "")
}

func TestAnalytics_ConcurrentTriggersIssueExactlyOneOpenSet(t *testing.T) {
	w := newInterventionWorld(t)
	w.seedLecture(w.child.ID, w.scope, 300, 600, 30, nil)
	startHarness(t, studyFlowDistractionQuiz, map[string]func(http.ResponseWriter){studyFlowDistractionQuiz: jsonReply(quizReplyBody(1, 320))})
	var wg sync.WaitGroup
	results := make(chan error, 4)
	sets := make(chan *InterventionQuizSet, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			set, err := w.trigger(w.child.ID, 600)
			results <- err
			sets <- set
		}()
	}
	wg.Wait()
	close(results)
	close(sets)
	issued := 0
	for set := range sets {
		if set != nil {
			issued++
		}
	}
	var open int64
	w.db.Model(&model.SessionQuizIntervention{}).Where("status = 'open'").Count(&open)
	if issued != 1 || open != 1 {
		t.Fatalf("exactly one open set must exist: issued=%d open=%d", issued, open)
	}
	for err := range results {
		if err != nil {
			wantKnown(t, err, 409, "STUDY_QUIZ_OPEN")
		}
	}
}

// A live room's per-student attention data is readable only by the host and teachers of the room's own class:
// not by the course instructor, nor by a teacher of another class of the same course.
func TestAnalytics_LiveAccessIsLimitedToHostAndRoomClassTeachers(t *testing.T) {
	w := newInterventionWorld(t)
	var course model.Course
	w.must(w.db.First(&course, "instructor_id = ?", w.teacher.ID).Error)
	host := w.parentLinkFixture.user("live-host", "TEACHER")
	coTeacher := w.parentLinkFixture.user("live-co", "TEACHER")
	otherClassTeacher := w.parentLinkFixture.user("live-other", "TEACHER")
	// Built by hand: w.class makes w.teacher (the course instructor) a teacher of every class it creates.
	roomClass := model.Class{Name: "Lớp live", Status: "active", CourseID: &course.ID}
	otherClass := model.Class{Name: "Lớp khác cùng khoá", Status: "active", CourseID: &course.ID}
	w.must(w.db.Create(&roomClass).Error)
	w.must(w.db.Create(&otherClass).Error)
	w.must(w.db.Create(&model.StudentClass{StudentID: w.child.ID, ClassID: roomClass.ID, Status: "active"}).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: coTeacher.ID, ClassID: roomClass.ID, Role: "assistant"}).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: otherClassTeacher.ID, ClassID: otherClass.ID, Role: "assistant"}).Error)
	live := model.LivestreamSession{Title: "Buổi live", HostID: host.ID, ClassID: roomClass.ID, CourseID: &course.ID, RoomName: "room-" + uuid.NewString()}
	w.must(w.db.Create(&live).Error)
	w.scope = StudyScope{SessionID: live.ID.String()}
	w.record(w.child.ID, w.bin(w.child.ID, 0, 80, false))

	read := func(caller uuid.UUID) error {
		_, err := w.svc.GetAnalytics(context.Background(), w.scope, caller, false, w.child.ID)
		return err
	}
	for name, caller := range map[string]uuid.UUID{"host": host.ID, "teacher of the room's class": coTeacher.ID} {
		if err := read(caller); err != nil {
			t.Fatalf("%s must read the live analytics: %v", name, err)
		}
	}
	for name, caller := range map[string]uuid.UUID{
		"course instructor":                     w.teacher.ID,
		"teacher of another class, same course": otherClassTeacher.ID,
	} {
		if err := read(caller); err == nil {
			t.Fatalf("%s must not read per-student live analytics", name)
		}
	}
	// The same people still count as teachers for the VOD lesson of that course.
	w.scope = StudyScope{LessonID: w.lesson.ID.String()}
	if err := read(otherClassTeacher.ID); err != nil {
		t.Fatalf("a class teacher of the course keeps VOD access: %v", err)
	}
}
