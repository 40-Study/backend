package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestJudgeMemoryExceeded_KilledForMemoryOrAtTheLimit(t *testing.T) {
	cases := []struct {
		name string
		r    dto.Judge0ResponseDTO
		want bool
	}{
		{"killed by the memory cgroup", dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 11}, Message: "Memory limit exceeded", Memory: 90000}, true},
		{"runtime error at the limit", dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 12}, Memory: 131072}, true},
		{"plain runtime error", dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 11}, Memory: 9000, Message: "Exited with error status 1"}, false},
		{"accepted at the limit is still accepted", dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 3}, Memory: 131072}, false},
		{"time limit", dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 5}, Memory: 131072}, false},
	}
	for _, c := range cases {
		if got := judgeMemoryExceeded(&c.r, 131072); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestJudgeOneTest_MemoryAndTimeLimitAreReportedAsVerdicts(t *testing.T) {
	judge := judgeAnswering(dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 11}, Message: "Memory limit exceeded", Memory: 131072})
	r, err := judgeOneTest(context.Background(), judge, createJudge0Request("x", 71, "", "", 2, 131072))
	if err != nil || codeVerdictOf(r) != "MEMORY_LIMIT" || assignmentVerdictOf(r) != model.VerdictMemoryLimitExceed {
		t.Fatalf("memory kill: %+v err=%v", r, err)
	}
	// A program stopped by the wall clock used almost no CPU: report the time it was allowed, not 20 ms.
	judge = judgeAnswering(dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 5}, Time: "0.020", WallTime: "4.004"})
	if r, _ = judgeOneTest(context.Background(), judge, createJudge0Request("x", 71, "", "", 2, 131072)); r.Time != "4.004" {
		t.Fatalf("sleeping TLE time = %q, want the wall time 4.004", r.Time)
	}
	judge = judgeAnswering(dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 5}, Time: "0.020"})
	if r, _ = judgeOneTest(context.Background(), judge, createJudge0Request("x", 71, "", "", 2, 131072)); r.Time != "2.000" {
		t.Fatalf("TLE without wall time = %q, want the 2 s limit", r.Time)
	}
}

func TestHTTPJudge0Client_HugeOutputIsARuntimeErrorNotAnOutage(t *testing.T) {
	huge := `{"status":{"id":3},"stdout":"` + strings.Repeat("QUFB", judge0MaxAnswerBytes/4+10) + `"}`
	var query string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		_, _ = w.Write([]byte(huge))
	}))
	defer server.Close()
	r, err := judgeOneTest(context.Background(), NewHTTPJudge0Client(server.URL), createJudge0Request("print('A'*10**7)", 71, "", "", 2, 131072))
	if err != nil {
		t.Fatalf("large output became %v, want a verdict", err)
	}
	if codeVerdictOf(r) != "RUNTIME_ERROR" || !strings.Contains(r.Stderr, "quá nhiều dữ liệu") {
		t.Fatalf("large output: %+v", r)
	}
	if !strings.Contains(query, "wall_time") || !strings.Contains(query, "exit_code") {
		t.Fatalf("Judge0 fields not requested: %s", query)
	}
}

func TestExecuteCode_ExitCodeIsTheProgramsAndStatusIsSeparate(t *testing.T) {
	three := 3
	s := &SubmissionService{judge0Client: judgeAnswering(dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 11}, ExitCode: &three, Stderr: "boom"})}
	r, err := s.ExecuteCode(context.Background(), dto.ExecuteCodeDTO{Language: "python", Code: "import sys\nsys.exit(3)"})
	if err != nil || r.ExitCode != 3 || r.StatusID != 11 || r.Verdict != "RUNTIME_ERROR" {
		t.Fatalf("sys.exit(3): %+v err=%v", r, err)
	}
	s.judge0Client = judgeAnswering(dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: 5}, Time: "0.01", WallTime: "10.002"})
	if r, err = s.ExecuteCode(context.Background(), dto.ExecuteCodeDTO{Language: "python", Code: "while True: pass"}); err != nil || r.ExitCode != 0 || r.StatusID != 5 || r.Verdict != "TIME_LIMIT" || r.Time != "10.002" {
		t.Fatalf("time limit: %+v err=%v", r, err)
	}
}

func TestInvalidSourceCode_BlankOrOversized(t *testing.T) {
	for code, want := range map[string]bool{"": true, "  \n\t ": true, "print(1)": false, strings.Repeat("a", maxJudgeSourceBytes): false, strings.Repeat("a", maxJudgeSourceBytes+1): true} {
		if got := invalidSourceCode(code, ""); got != want {
			t.Errorf("code of %d bytes: got %v, want %v", len(code), got, want)
		}
	}
	if !invalidSourceCode("print(1)", strings.Repeat("1", maxJudgeStdinBytes+1)) {
		t.Error("oversized stdin accepted")
	}
}

func TestJudgeCodeTests_ManyTimeLimitedTestsStopAtTheBudgetInsteadOfAnOutage(t *testing.T) {
	// 20 tests that each hit the time limit: the request budget only fits a few runs. The rest are
	// counted as time limit, not reported as JUDGE_UNAVAILABLE.
	useShortJudgeTestBudget(t, 30*time.Millisecond)
	judge := &slowJudge{status: 5, each: 50 * time.Millisecond}
	tests := make([]dto.ContestCodeTest, 20)
	for i := range tests {
		tests[i] = dto.ContestCodeTest{Input: "1", ExpectedOutput: "1", Hidden: i > 1}
	}
	req := dto.ContestCodeRequest{RequestID: uuid.New(), Language: "python", Code: "while True: pass"}
	result, err := judgeCodeTests(context.Background(), judge, req, uuid.New(), tests, 100, 2, 128, true)
	if err != nil {
		t.Fatalf("all-TLE submission became %v", err)
	}
	if result.Status != "TIME_LIMIT" || len(result.Tests) != 20 || result.Passed != 0 || judge.calls >= 20 {
		t.Fatalf("status=%s tests=%d passed=%d judged=%d, want TIME_LIMIT on 20 tests without judging them all", result.Status, len(result.Tests), result.Passed, judge.calls)
	}
	for _, tc := range result.Tests {
		if tc.Status != "TIME_LIMIT" {
			t.Fatalf("test %d: %s", tc.Number, tc.Status)
		}
	}
	// Without an earlier time limit, a judge that stops answering is still an outage.
	if _, err := judgeCodeTests(context.Background(), &stallingJudge{stall: time.Second}, req, uuid.New(), tests[:2], 100, 2, 128, true); !errors.Is(err, ErrJudgeUnavailable) {
		t.Fatalf("stalled judge: %v", err)
	}
}

func TestAssignmentLateness_GraceLateDaysPenaltyAndWindow(t *testing.T) {
	end := time.Date(2026, 11, 22, 17, 0, 0, 0, time.UTC)
	a := &model.Assignment{EndTime: &end, GracePeriodMinutes: 15, AllowLateSubmission: true, LatePenaltyPercent: 10, MaxLateDays: 3}
	cases := []struct {
		at          time.Duration
		late        bool
		penalty     int
		errCodeWant string
	}{
		{-time.Hour, false, 0, ""},
		{10 * time.Minute, false, 0, ""}, // inside the grace period
		{20 * time.Minute, true, 10, ""}, // first late day
		{25 * time.Hour, true, 20, ""},
		{72 * time.Hour, true, 30, ""},
		{72*time.Hour + time.Minute, false, 0, "ASSIGNMENT_LATE_WINDOW_CLOSED"},
	}
	for _, c := range cases {
		late, penalty, err := assignmentLateness(a, end.Add(c.at))
		var ce *ContestError
		if c.errCodeWant != "" {
			if !errors.As(err, &ce) || ce.Code != c.errCodeWant || ce.Status != 409 {
				t.Errorf("at %v: err=%v, want %s", c.at, err, c.errCodeWant)
			}
			continue
		}
		if err != nil || late != c.late || penalty != c.penalty {
			t.Errorf("at %v: late=%v penalty=%d err=%v, want %v %d", c.at, late, penalty, err, c.late, c.penalty)
		}
	}
	closed := *a
	closed.AllowLateSubmission = false
	if _, _, err := assignmentLateness(&closed, end.Add(time.Hour)); !errors.Is(err, ErrAssignmentDeadlinePassed) {
		t.Errorf("late without allow_late_submission: %v", err)
	}
	heavy := *a
	heavy.LatePenaltyPercent, heavy.MaxLateDays = 60, 0
	if _, penalty, err := assignmentLateness(&heavy, end.Add(10*24*time.Hour)); err != nil || penalty != 100 {
		t.Errorf("penalty must cap at 100 and max_late_days 0 must not close the window: %d %v", penalty, err)
	}
	if late, _, err := assignmentLateness(&model.Assignment{}, end); late || err != nil {
		t.Errorf("no end_time: late=%v err=%v", late, err)
	}
}

func TestAssignmentNeedsTestCases_OnlyCodeAssignments(t *testing.T) {
	for langs, want := range map[string]bool{"python": true, "python,cpp": true, "json": false, "text": false, "dart": false, "": false} {
		var list []string
		if langs != "" {
			list = strings.Split(langs, ",")
		}
		if got := assignmentNeedsTestCases(list); got != want {
			t.Errorf("%q: got %v, want %v", langs, got, want)
		}
	}
}

// judgeAnswering is a Judge0 that always answers r.
type fixedJudge struct{ r dto.Judge0ResponseDTO }

func judgeAnswering(r dto.Judge0ResponseDTO) *fixedJudge { return &fixedJudge{r: r} }

func (j *fixedJudge) Submit(context.Context, dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	out := j.r
	return &out, nil
}
func (j *fixedJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, errors.New("not used")
}

// slowJudge answers status after each, honouring the caller's deadline.
type slowJudge struct {
	status int
	each   time.Duration
	calls  int
}

func (j *slowJudge) Submit(ctx context.Context, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	j.calls++
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(j.each):
	}
	return &dto.Judge0ResponseDTO{Status: dto.Judge0StatusDTO{ID: j.status}, Time: "2.0"}, nil
}
func (j *slowJudge) GetResult(context.Context, string) (*dto.Judge0ResponseDTO, error) {
	return nil, errors.New("not used")
}
