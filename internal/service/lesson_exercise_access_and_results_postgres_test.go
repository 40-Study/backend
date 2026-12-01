package service

// Course exercises: the CRUD read routes follow lesson access, lesson results apply pass_percentage,
// and an idempotent replay answers the stored per-test detail.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestExerciseCanRead_ManagersAndLearnersWhoMayOpenTheLesson(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	owner, otherTeacher, learner := f.user("ex-owner"), f.user("ex-other"), f.user("ex-learner")
	course := f.course(owner)
	lesson := f.lessonOf(course)
	exercise := model.CourseExercise{Title: "Sum", Description: "d", Language: pq.StringArray{"python"}, TimeLimit: 2, MemoryLimit: 128, PassPercentage: 100}
	orphan := model.CourseExercise{Title: "Orphan", Description: "d", Language: pq.StringArray{"python"}, TimeLimit: 2, MemoryLimit: 128, PassPercentage: 100, CreatedBy: &otherTeacher.ID}
	for _, ex := range []*model.CourseExercise{&exercise, &orphan} {
		if err := f.db.Create(ex).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := f.db.Create(&model.LessonContent{LessonID: lesson.ID, Type: "exercise", ExerciseID: &exercise.ID}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewExerciseService(repository.NewExerciseRepository(f.db), nil, nil)

	s.SetLessonJudge(nil, lessonCodeAccessStub{exerciseID: exercise.ID, denied: true})
	for name, c := range map[string]struct {
		user  uuid.UUID
		admin bool
		want  bool
	}{"course instructor": {owner.ID, false, true}, "admin": {learner.ID, true, true}, "learner without access": {learner.ID, false, false}, "other teacher": {otherTeacher.ID, false, false}} {
		if got, err := s.CanRead(ctx, exercise.ID, c.user, c.admin); err != nil || got != c.want {
			t.Errorf("%s: CanRead=%v err=%v, want %v", name, got, err, c.want)
		}
	}
	// Enrolled (or free preview): the lesson opens, so the exercise reads.
	s.SetLessonJudge(nil, lessonCodeAccessStub{exerciseID: exercise.ID})
	if got, err := s.CanRead(ctx, exercise.ID, learner.ID, false); err != nil || !got {
		t.Fatalf("learner who may open the lesson: %v %v", got, err)
	}
	// Not shown in any lesson: only its managers read it.
	if got, _ := s.CanRead(ctx, orphan.ID, learner.ID, false); got {
		t.Fatal("exercise outside any lesson readable by a learner")
	}

	list := func(manager *uuid.UUID) map[uuid.UUID]bool {
		out, err := s.ListExercises(ctx, 1, 50, manager)
		if err != nil {
			t.Fatal(err)
		}
		ids := map[uuid.UUID]bool{}
		for _, ex := range out.Data {
			ids[ex.ID] = true
		}
		return ids
	}
	if ids := list(&owner.ID); !ids[exercise.ID] || ids[orphan.ID] {
		t.Fatalf("instructor list: %v", ids)
	}
	if ids := list(&learner.ID); len(ids) != 0 {
		t.Fatalf("learner list: %v", ids)
	}
	if ids := list(nil); !ids[exercise.ID] || !ids[orphan.ID] {
		t.Fatalf("admin list: %v", ids)
	}
}

func TestLessonSubmit_PassPercentageAndReplayKeepTestDetail(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	user := f.user("lesson-pass")
	exercise := model.CourseExercise{Title: "Sum", Description: "d", Language: pq.StringArray{"python"}, TimeLimit: 2, MemoryLimit: 128, PassPercentage: 50}
	if err := f.db.Create(&exercise).Error; err != nil {
		t.Fatal(err)
	}
	cases := []model.ExerciseTestCase{{ExerciseID: exercise.ID, Input: "2 3", ExpectedOutput: "5", DisplayOrder: 0}, {ExerciseID: exercise.ID, Input: "secret", ExpectedOutput: "hidden-answer", IsHidden: true, DisplayOrder: 1}}
	if err := f.db.Create(&cases).Error; err != nil {
		t.Fatal(err)
	}
	// Passes the public test only.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req dto.Judge0SubmissionDTO
		_ = json.NewDecoder(r.Body).Decode(&req)
		stdin, _ := base64.StdEncoding.DecodeString(req.Stdin)
		status, out := 4, "0"
		if string(stdin) == "2 3" {
			status, out = 3, "5"
		}
		_ = json.NewEncoder(w).Encode(dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: status}, Stdout: base64.StdEncoding.EncodeToString([]byte(out))})
	}))
	defer server.Close()
	s := NewExerciseService(repository.NewExerciseRepository(f.db), nil, nil)
	s.SetLessonJudge(NewHTTPJudge0Client(server.URL), lessonCodeAccessStub{exerciseID: exercise.ID})
	lesson := uuid.New()

	req := dto.ContestCodeRequest{RequestID: uuid.New(), Language: "python", Code: "print(5)"}
	first, err := s.JudgeLessonCode(ctx, lesson, exercise.ID, user, false, req, true)
	if err != nil || first.Status != "WRONG_ANSWER" || first.Score != 50 || first.PassPercentage != 50 || first.IsPassed == nil || !*first.IsPassed {
		t.Fatalf("half the tests at pass_percentage 50: %+v err=%v", first, err)
	}
	replay, err := s.JudgeLessonCode(ctx, lesson, exercise.ID, user, false, req, true)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(first.Tests)
	got, _ := json.Marshal(replay.Tests)
	if string(got) != string(want) || len(replay.Tests) != 2 || replay.IsPassed == nil || !*replay.IsPassed {
		t.Fatalf("replay tests=%s passed=%v, want %s", got, replay.IsPassed, want)
	}
	if replay.Tests[1].Expected != "" || replay.Tests[1].Output != "" {
		t.Fatalf("stored hidden test detail leaked: %+v", replay.Tests[1])
	}
	detail, err := s.LessonCode(ctx, lesson, exercise.ID, user, false)
	if err != nil || detail.LastSubmission == nil || len(detail.LastSubmission.Tests) != 2 || !*detail.LastSubmission.IsPassed {
		t.Fatalf("last submission: %+v err=%v", detail.LastSubmission, err)
	}

	if err := f.db.Model(&exercise).Update("pass_percentage", 100).Error; err != nil {
		t.Fatal(err)
	}
	strict, err := s.JudgeLessonCode(ctx, lesson, exercise.ID, user, false, dto.ContestCodeRequest{RequestID: uuid.New(), Language: "python", Code: "print(5)"}, true)
	if err != nil || strict.IsPassed == nil || *strict.IsPassed {
		t.Fatalf("half the tests at pass_percentage 100: %+v err=%v", strict, err)
	}
}
