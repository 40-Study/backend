package service

// Class-assignment submission rules: deadline and late penalty, code assignments need test cases,
// source size and blank code, one code submission graded at a time per student and assignment.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func (e *liveJudgeEnv) submit(code string) (*model.Submission, error) {
	return e.svc.Submit(context.Background(), false, dto.CreateSubmissionDTO{AssignmentID: e.assignment.ID.String(), UserID: e.student.ID.String(), Language: "python", Code: code})
}

func (e *liveJudgeEnv) setAssignment(t *testing.T, fields map[string]interface{}) {
	t.Helper()
	if err := e.f.db.Model(&model.Assignment{}).Where("id = ?", e.assignment.ID).Updates(fields).Error; err != nil {
		t.Fatal(err)
	}
}

func (e *liveJudgeEnv) submissionCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := e.f.db.Model(&model.Submission{}).Where("assignment_id = ?", e.assignment.ID).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *liveJudgeEnv) assignmentService() *AssignmentService {
	return NewAssignmentService(repository.NewAssignmentRepository(e.f.db), repository.NewTestCaseRepository(e.f.db),
		repository.NewSubmissionRepository(e.f.db), repository.NewClassRepository(e.f.db), nil)
}

func errCode(err error) string {
	var ce *ContestError
	if errors.As(err, &ce) {
		return ce.Code
	}
	return ""
}

func TestAssignmentSubmit_DeadlineLateWindowAndPenalty(t *testing.T) {
	e := newLiveJudgeEnv(t, &stallingJudge{status: 3})

	e.setAssignment(t, map[string]interface{}{"end_time": time.Now().Add(-time.Hour), "allow_late_submission": false, "grace_period_minutes": 15})
	if _, err := e.submit("print(input())"); !errors.Is(err, ErrAssignmentDeadlinePassed) {
		t.Fatalf("after the deadline without late submission: %v", err)
	}
	// Managers and admins are not bound by the deadline (they test the assignment).
	admin, err := e.svc.Submit(context.Background(), true, dto.CreateSubmissionDTO{AssignmentID: e.assignment.ID.String(), UserID: e.f.user("live-admin").ID.String(), Language: "python", Code: "print(input())"})
	if err != nil || admin.IsLate {
		t.Fatalf("admin submit after the deadline: %+v %v", admin, err)
	}
	waitForGradedSubmission(t, e.f.db, admin.ID)
	if err := e.f.db.Where("id = ?", admin.ID).Delete(&model.Submission{}).Error; err != nil {
		t.Fatal(err)
	}
	e.setAssignment(t, map[string]interface{}{"end_time": time.Now().Add(-5 * time.Minute)})
	if sub, err := e.submit("print(input())"); err != nil || sub.IsLate {
		t.Fatalf("inside the grace period: %+v %v", sub, err)
	}
	waitForGradedSubmission(t, e.f.db, e.latestID(t))

	e.setAssignment(t, map[string]interface{}{"end_time": time.Now().Add(-5 * 24 * time.Hour), "allow_late_submission": true, "max_late_days": 3, "late_penalty_percent": 10})
	if _, err := e.submit("print(input())"); errCode(err) != "ASSIGNMENT_LATE_WINDOW_CLOSED" {
		t.Fatalf("after max_late_days: %v", err)
	}
	if n := e.submissionCount(t); n != 1 {
		t.Fatalf("rejected submissions were stored: %d rows", n)
	}

	e.setAssignment(t, map[string]interface{}{"end_time": time.Now().Add(-30 * time.Hour)})
	sub, err := e.submit("print(input())")
	if err != nil || !sub.IsLate || sub.LatePenaltyPercent != 20 {
		t.Fatalf("second late day: %+v err=%v, want late with 20%% penalty", sub, err)
	}
	graded := waitForGradedSubmission(t, e.f.db, sub.ID)
	if dto := e.svc.toResponseDTO(graded); graded.Verdict != model.VerdictAccepted || graded.Score != 80 || dto.Score != 80 || !dto.IsLate || dto.LatePenaltyPercent != 20 {
		t.Fatalf("late accepted submission: verdict=%s %+v, want score 80", graded.Verdict, dto)
	}
	// The sandbox's last submission says why 2/2 scored 80.
	sandbox, err := e.assignmentService().GetSandbox(context.Background(), e.assignment.ID, e.student.ID)
	if err != nil || sandbox.LastSubmission == nil {
		t.Fatalf("sandbox: %+v err=%v", sandbox, err)
	}
	if last := sandbox.LastSubmission; last.Score != 80 || !last.IsLate || last.LatePenaltyPercent != 20 {
		t.Fatalf("sandbox last_submission: %+v, want score 80, is_late, penalty 20", last)
	}
}

func (e *liveJudgeEnv) latestID(t *testing.T) uuid.UUID {
	t.Helper()
	var row model.Submission
	if err := e.f.db.Order("created_at DESC").First(&row, "assignment_id = ?", e.assignment.ID).Error; err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func TestAssignmentCodeNeedsTestCases_PublishDeleteAndGrading(t *testing.T) {
	judge := &stallingJudge{status: 3}
	e := newLiveJudgeEnv(t, judge)
	assignments := e.assignmentService()
	ctx := context.Background()

	var tests []model.TestCase
	if err := e.f.db.Where("assignment_id = ?", e.assignment.ID).Find(&tests).Error; err != nil || len(tests) != 2 {
		t.Fatalf("fixture tests: %v %d", err, len(tests))
	}
	if err := assignments.DeleteTestCase(ctx, e.assignment.ID, tests[0].ID); err != nil {
		t.Fatalf("deleting one of two tests: %v", err)
	}
	if err := assignments.DeleteTestCase(ctx, e.assignment.ID, tests[1].ID); !errors.Is(err, ErrAssignmentNoTestCases) {
		t.Fatalf("deleting the last test of a published code assignment: %v", err)
	}

	// A draft code assignment without tests cannot be published; a quiz (json) can.
	draft := model.Assignment{ClassID: e.assignment.ClassID, Type: "homework", Title: "No tests", Description: "d", Language: []string{"python"}, TimeLimit: 2, MemoryLimit: 128}
	quiz := model.Assignment{ClassID: e.assignment.ClassID, Type: "homework", Title: "Quiz", Description: "d", Language: []string{"json"}}
	for _, a := range []*model.Assignment{&draft, &quiz} {
		if err := e.f.db.Create(a).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := assignments.Publish(ctx, draft.ID, nil); !errors.Is(err, ErrAssignmentNoTestCases) {
		t.Fatalf("publishing a code assignment without tests: %v", err)
	}
	if _, err := assignments.Publish(ctx, quiz.ID, nil); err != nil {
		t.Fatalf("publishing a quiz: %v", err)
	}

	// An assignment published before this rule, still without tests: code is never "accepted".
	legacy := model.Assignment{ClassID: e.assignment.ClassID, Type: "homework", Title: "Legacy", Description: "d", Language: []string{"python"}, IsPublished: true, TimeLimit: 2, MemoryLimit: 128}
	if err := e.f.db.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	row := model.Submission{AssignmentID: legacy.ID, UserID: e.student.ID, Language: "python", Code: "this is not code(((", Verdict: model.VerdictPending}
	if err := e.f.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	calls := judge.calls
	if err := e.svc.ProcessSubmission(ctx, row.ID); err != nil {
		t.Fatal(err)
	}
	var after model.Submission
	if err := e.f.db.First(&after, "id = ?", row.ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.Verdict != model.VerdictPending || judge.calls != calls {
		t.Fatalf("0-test assignment graded as %s (judge calls %d -> %d), want pending for manual grading", after.Verdict, calls, judge.calls)
	}
}

func TestAssignmentSubmitAndRun_BlankOrOversizedCodeIsAValidationError(t *testing.T) {
	judge := &stallingJudge{status: 3}
	e := newLiveJudgeEnv(t, judge)
	var ve *ContestValidationError
	for _, code := range []string{"   \n\t", strings.Repeat("x", maxJudgeSourceBytes+1)} {
		if _, err := e.submit(code); !errors.As(err, &ve) {
			t.Errorf("submit of %d bytes: %v, want a validation error", len(code), err)
		}
		if _, err := e.svc.RunCode(context.Background(), e.student.ID, false, dto.RunCodeDTO{AssignmentID: e.assignment.ID.String(), Language: "python", Code: code}); !errors.As(err, &ve) {
			t.Errorf("run of %d bytes: %v", len(code), err)
		}
	}
	if _, err := e.svc.RunCustomCode(context.Background(), e.student.ID, false, dto.RunCustomCodeDTO{AssignmentID: e.assignment.ID.String(), Language: "python", Code: "print(1)", CustomInput: strings.Repeat("1", maxJudgeStdinBytes+1)}); !errors.As(err, &ve) {
		t.Errorf("oversized custom input: %v", err)
	}
	if n := e.submissionCount(t); n != 0 || judge.calls != 0 {
		t.Fatalf("invalid code reached storage (%d rows) or the judge (%d calls)", n, judge.calls)
	}
}

// gateJudge holds every job until release is closed.
type gateJudge struct {
	release chan struct{}
	mu      sync.Mutex
	calls   int
}

func (j *gateJudge) Submit(ctx context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	j.mu.Lock()
	j.calls++
	j.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-j.release:
	}
	return &dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 3}, Stdout: req.ExpectedOutput, Time: "0.01"}, nil
}
func (j *gateJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, errors.New("not used")
}

func TestAssignmentSubmit_ParallelCodeSubmitsGradeOneAtATime(t *testing.T) {
	judge := &gateJudge{release: make(chan struct{})}
	e := newLiveJudgeEnv(t, judge)
	const n = 6
	var wg sync.WaitGroup
	results := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, results[i] = e.submit("print(input())")
		}(i)
	}
	wg.Wait()
	created, busy := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			created++
		case errors.Is(err, ErrAssignmentJudgeBusy):
			busy++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	if created != 1 || busy != n-1 || e.submissionCount(t) != 1 {
		t.Fatalf("created=%d busy=%d rows=%d, want 1 graded and %d JUDGE_BUSY", created, busy, e.submissionCount(t), n-1)
	}
	close(judge.release)
	waitForGradedSubmission(t, e.f.db, e.latestID(t))
	if _, err := e.submit("print(input())"); err != nil {
		t.Fatalf("submit after the previous one was graded: %v", err)
	}
	waitForGradedSubmission(t, e.f.db, e.latestID(t))
}

// funcJudge answers each job with fn(request).
type funcJudge struct {
	mu    sync.Mutex
	calls int
	fn    func(dto.Judge0SubmissionDTO) dto.Judge0ResponseDTO
}

func (j *funcJudge) Submit(_ context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	j.mu.Lock()
	j.calls++
	j.mu.Unlock()
	r := j.fn(req)
	return &r, nil
}
func (j *funcJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, errors.New("not used")
}

func TestAssignmentSubmit_CompileOutputAndPerTestResults(t *testing.T) {
	judge := &funcJudge{fn: func(dto.Judge0SubmissionDTO) dto.Judge0ResponseDTO {
		return dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 6}, CompileOutput: "main.cpp:1: error: expected ';'"}
	}}
	e := newLiveJudgeEnv(t, judge)
	row := e.submitAndWait(t, "int main(){")
	resp := e.svc.toResponseDTO(row)
	if row.Verdict != model.VerdictCompilationError || resp.CompileOutput != "main.cpp:1: error: expected ';'" || judge.calls != 1 {
		t.Fatalf("compile error: verdict=%s compile_output=%q judge calls=%d", row.Verdict, resp.CompileOutput, judge.calls)
	}
	if len(resp.Tests) != 2 || resp.Tests[0].Status != "compilation_error" || resp.Tests[1].Status != "compilation_error" || !resp.Tests[1].Hidden {
		t.Fatalf("compile error tests: %+v", resp.Tests)
	}

	// Public test passes, hidden test crashes with its data in stderr: the stderr stays private.
	judge.fn = func(req dto.Judge0SubmissionDTO) dto.Judge0ResponseDTO {
		if req.Stdin == "2" {
			return dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 11}, Stderr: "ValueError: secret-hidden-input 2", Time: "0.050"}
		}
		return dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 3}, Stdout: req.ExpectedOutput, Time: "0.020"}
	}
	row = e.submitAndWait(t, "print(input())")
	resp = e.svc.toResponseDTO(row)
	if row.Verdict != model.VerdictRuntimeError || resp.CompileOutput != "" || len(resp.Tests) != 2 {
		t.Fatalf("hidden runtime error: verdict=%s compile_output=%q tests=%+v", row.Verdict, resp.CompileOutput, resp.Tests)
	}
	public, hidden := resp.Tests[0], resp.Tests[1]
	if public.Status != "accepted" || public.Input != "1" || public.Expected != "1" || public.Output != "1" || public.ExecutionTime != 20 {
		t.Fatalf("public test: %+v", public)
	}
	if hidden.Status != "runtime_error" || !hidden.Hidden || hidden.Input != "" || hidden.Output != "" || hidden.Error != "" || hidden.Expected != "" {
		t.Fatalf("hidden test leaks data: %+v", hidden)
	}
	raw, _ := json.Marshal(row)
	if strings.Contains(string(raw), "secret-hidden") || !strings.Contains(string(raw), `"tests":[`) {
		t.Fatalf("GET /submissions/:id body: %s", raw)
	}
}

func TestAssignmentSubmit_NoTestCasesIsRejectedUpFront(t *testing.T) {
	judge := &stallingJudge{status: 3}
	e := newLiveJudgeEnv(t, judge)
	if err := e.f.db.Where("assignment_id = ?", e.assignment.ID).Delete(&model.TestCase{}).Error; err != nil {
		t.Fatal(err)
	}
	// Published before tests were required: code is refused, never stored to wait for a verdict.
	for i := 0; i < 2; i++ {
		_, err := e.submit("print(input())")
		var ce *ContestError
		if !errors.As(err, &ce) || ce.Code != "ASSIGNMENT_NO_TEST_CASES" || ce.Status != 400 || strings.Contains(ce.Message, "công bố") {
			t.Fatalf("submit %d to a code assignment without tests: %v (want the student-facing message)", i, err)
		}
	}
	if n := e.submissionCount(t); n != 0 || judge.calls != 0 {
		t.Fatalf("rows=%d judge calls=%d, want nothing stored or judged", n, judge.calls)
	}
}

func TestAssignmentSubmit_LateQuizScoreMatchesStoredScore(t *testing.T) {
	e := newLiveJudgeEnv(t, &stallingJudge{status: 3})
	quiz := `{"type":"multiple_choice","questions":[{"question":"1+1","answers":["1","2"],"correctIndex":1},{"question":"2+2","answers":["4","5"],"correctIndex":0}]}`
	e.setAssignment(t, map[string]interface{}{"language": pq.StringArray{"json"}, "starter_code": quiz,
		"end_time": time.Now().Add(-30 * time.Hour), "allow_late_submission": true, "late_penalty_percent": 10, "max_late_days": 3})
	sub, err := e.svc.Submit(context.Background(), false, dto.CreateSubmissionDTO{AssignmentID: e.assignment.ID.String(), UserID: e.student.ID.String(), Language: "json", Code: `{"answers":[1,0]}`})
	if err != nil || sub.LatePenaltyPercent != 20 {
		t.Fatalf("late quiz submit: %+v err=%v", sub, err)
	}
	row := waitForGradedSubmission(t, e.f.db, sub.ID)
	var saved struct {
		Score int `json:"score"`
	}
	if err := json.Unmarshal([]byte(row.Code), &saved); err != nil {
		t.Fatal(err)
	}
	if row.Score != 80 || saved.Score != 80 {
		t.Fatalf("late quiz: column score=%d, score in saved answers=%d, want both 80", row.Score, saved.Score)
	}
}

func TestAssignmentCreateUpdate_ExplicitZeroLateSettingsStayZero(t *testing.T) {
	e := newLiveJudgeEnv(t, &stallingJudge{status: 3})
	assignments := e.assignmentService()
	ctx := context.Background()
	zero := 0
	stored := func(id uuid.UUID) model.Assignment {
		t.Helper()
		var a model.Assignment
		if err := e.f.db.First(&a, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return a
	}
	base := dto.CreateAssignmentDTO{ClassID: e.assignment.ClassID.String(), Title: "Late rules", Description: "d", Difficulty: "easy", Language: []string{"python"}}

	explicit := base
	explicit.GracePeriodMinutes, explicit.LatePenaltyPercent, explicit.MaxLateDays = &zero, &zero, &zero
	created, err := assignments.Create(ctx, e.student.ID, true, explicit)
	if err != nil {
		t.Fatal(err)
	}
	if a := stored(created.ID); a.GracePeriodMinutes != 0 || a.LatePenaltyPercent != 0 || a.MaxLateDays != 0 {
		t.Fatalf("explicit 0 stored as grace=%d penalty=%d days=%d", a.GracePeriodMinutes, a.LatePenaltyPercent, a.MaxLateDays)
	}

	omitted, err := assignments.Create(ctx, e.student.ID, true, base)
	if err != nil {
		t.Fatal(err)
	}
	if a := stored(omitted.ID); a.GracePeriodMinutes != 15 || a.LatePenaltyPercent != 10 || a.MaxLateDays != 3 || a.AllowLateSubmission {
		t.Fatalf("omitted settings: grace=%d penalty=%d days=%d allow=%v, want defaults 15/10/3/false", a.GracePeriodMinutes, a.LatePenaltyPercent, a.MaxLateDays, a.AllowLateSubmission)
	}

	allow := true
	if _, err := assignments.Update(ctx, omitted.ID, dto.UpdateAssignmentDTO{AllowLateSubmission: &allow, GracePeriodMinutes: &zero, LatePenaltyPercent: &zero, MaxLateDays: &zero}); err != nil {
		t.Fatal(err)
	}
	if a := stored(omitted.ID); a.GracePeriodMinutes != 0 || a.LatePenaltyPercent != 0 || a.MaxLateDays != 0 || !a.AllowLateSubmission {
		t.Fatalf("update to 0: %+v", a)
	}
	title := "renamed"
	if _, err := assignments.Update(ctx, omitted.ID, dto.UpdateAssignmentDTO{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if a := stored(omitted.ID); a.GracePeriodMinutes != 0 || !a.AllowLateSubmission {
		t.Fatalf("update without late fields changed them: %+v", a)
	}

	// Each out-of-range setting is reported under its own field name.
	over, negative := 101, -1
	for field, req := range map[string]dto.UpdateAssignmentDTO{
		"late_penalty_percent": {LatePenaltyPercent: &over},
		"max_late_days":        {MaxLateDays: &negative},
		"grace_period_minutes": {GracePeriodMinutes: &negative},
	} {
		var ve *ContestValidationError
		if _, err := assignments.Update(ctx, omitted.ID, req); !errors.As(err, &ve) || len(ve.Errors) != 1 || ve.Errors[0].Field != field {
			t.Errorf("%s out of range: %v", field, err)
		}
	}
}
