package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

const (
	// Judge0 answers 422 to a wall_time_limit above MAX_WALL_TIME_LIMIT (judge/judge0.conf).
	judgeMaxWallSeconds = 20.0
	// Compile, queue and transport time a job may take on top of the program's wall limit.
	judgeTestOverhead = 8 * time.Second
	// Backstop for the HTTP client; must outlast one job at the maximum wall limit plus overhead.
	judgeHTTPBackstop = 60 * time.Second
	// Lesson and contest grading answer within the request; the web proxy for them gives up at
	// 100 s, so the whole run is capped below that.
	judgeRequestBudgetCap = 90 * time.Second

	// Source and stdin caps shared by every judge entry point (class assignment, lesson, contest,
	// sandbox), so one request can never push megabytes into the shared Judge0 queue.
	maxJudgeSourceBytes = 60000
	maxJudgeStdinBytes  = 16000
	// Program output kept per public test in a result; the rest is cut so a stored result stays small.
	judgeShownOutputBytes = 16000
	// judge/init-cgroups.sh writes this Judge0 message when the kernel killed the run for memory.
	judgeMemoryLimitMessage = "Memory limit exceeded"

	// Memory limit range in MB for every judged problem. 64 MB lets every judge language start (measured
	// peak on the judge: Kotlin ~42 MB, Java ~30 MB, Node ~23 MB); 1500 MB stays under Judge0 MAX_MEMORY_LIMIT.
	minJudgeMemoryMB = 64
	maxJudgeMemoryMB = 1500
)

// validJudgeMemoryMB: memory limit of an assignment, exercise or contest problem, in MB.
func validJudgeMemoryMB(mb int) bool { return mb >= minJudgeMemoryMB && mb <= maxJudgeMemoryMB }

func errInvalidMemoryLimit() error {
	return invalidField("memory_limit", fmt.Sprintf("Giới hạn bộ nhớ phải từ %d đến %d MB.", minJudgeMemoryMB, maxJudgeMemoryMB))
}

// invalidSourceCode rejects empty, whitespace-only or oversized source, and oversized stdin.
func invalidSourceCode(code, stdin string) bool {
	return strings.TrimSpace(code) == "" || len(code) > maxJudgeSourceBytes || len(stdin) > maxJudgeStdinBytes
}

func errInvalidSourceCode() error {
	return invalidField("code", fmt.Sprintf("Mã nguồn không được để trống và tối đa %d byte (khoảng %d KB); dữ liệu vào tối đa %d byte.", maxJudgeSourceBytes, maxJudgeSourceBytes/1000, maxJudgeStdinBytes))
}

// clipJudgeText keeps the head of a long program output for display.
func clipJudgeText(s string) string {
	if len(s) <= judgeShownOutputBytes {
		return s
	}
	return strings.ToValidUTF8(s[:judgeShownOutputBytes], "") + "\n… (đã cắt bớt)"
}

// judgeCPUSeconds is the CPU limit sent to Judge0: the problem's seconds, else 5 s.
func judgeCPUSeconds(timeLimit int) float64 {
	if timeLimit > 0 && timeLimit <= 20 {
		return float64(timeLimit)
	}
	return 5
}

// judgeWallSeconds bounds sleeping or blocked programs, which the CPU limit never stops.
func judgeWallSeconds(cpuSeconds float64) float64 {
	if wall := 2 * cpuSeconds; wall < judgeMaxWallSeconds {
		return wall
	}
	return judgeMaxWallSeconds
}

// judgeTestBudget is the time one Judge0 job may take: its wall limit plus overhead. A slow program
// is stopped by Judge0 itself (status 5); our deadline firing means the judge is queued, overloaded
// or hung. A variable so tests can shrink it.
var judgeTestBudget = func(cpuSeconds float64) time.Duration {
	return time.Duration(judgeWallSeconds(cpuSeconds)*float64(time.Second)) + judgeTestOverhead
}

// judgeBudget is the deadline for grading n tests. It grows with the test count, so a submission
// whose tests all run to the wall limit is still graded instead of reported as an outage.
func judgeBudget(tests, timeLimit int) time.Duration {
	if tests < 1 {
		tests = 1
	}
	// One spare job's worth of margin for the queue and the database work around grading.
	return time.Duration(tests+1) * judgeTestBudget(judgeCPUSeconds(timeLimit))
}

// judgeRequestBudget is judgeBudget capped for grading done inside an HTTP request. Tests the
// judge has not answered by then make the run unavailable, never a verdict.
func judgeRequestBudget(tests, timeLimit int) time.Duration {
	if budget := judgeBudget(tests, timeLimit); budget < judgeRequestBudgetCap {
		return budget
	}
	return judgeRequestBudgetCap
}

// judgeOneTest submits one job. Only an answer from Judge0 is a verdict: a transport error, a 5xx,
// an expired deadline or a status outside 3..12 (queued, internal error) is ErrJudgeUnavailable.
// It also marks runs killed for memory and reports a time-limited run at no less than its limit.
func judgeOneTest(ctx context.Context, judge Judge0Client, req dto.Judge0SubmissionDTO) (*dto.Judge0ResponseDTO, error) {
	judged, err := judge.Submit(ctx, req)
	if err != nil || judged == nil || judged.Status.ID < 3 || judged.Status.ID > 12 {
		return nil, ErrJudgeUnavailable
	}
	judged.MemoryExceeded = judgeMemoryExceeded(judged, req.MemoryLimit)
	if judged.Status.ID == 5 {
		judged.Time = timeLimitedSeconds(judged, req.CPUTimeLimit)
	}
	return judged, nil
}

// judgeMemoryExceeded: a runtime error whose run the judge killed for memory, or that used its
// whole memory limit (memoryLimitKB, as sent to Judge0).
func judgeMemoryExceeded(r *dto.Judge0ResponseDTO, memoryLimitKB int) bool {
	if r.Status.ID < 7 || r.Status.ID > 12 {
		return false
	}
	return strings.Contains(r.Message, judgeMemoryLimitMessage) || (memoryLimitKB > 0 && r.Memory >= memoryLimitKB)
}

// timeLimitedSeconds is the time shown for a run stopped at its time limit. Judge0's CPU time is
// tiny for a program stopped by the wall clock (sleeping, blocked on input), so report the longest
// of CPU time, wall time and the CPU limit.
func timeLimitedSeconds(r *dto.Judge0ResponseDTO, cpuLimit float64) string {
	seconds := cpuLimit
	for _, v := range []string{r.Time, r.WallTime} {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > seconds {
			seconds = f
		}
	}
	return strconv.FormatFloat(seconds, 'f', 3, 64)
}

// codeVerdictOf is codeVerdict plus the memory limit, which Judge0 reports as a runtime error.
func codeVerdictOf(r *dto.Judge0ResponseDTO) string {
	if r.MemoryExceeded {
		return "MEMORY_LIMIT"
	}
	return codeVerdict(r.Status.ID)
}

// Shared grading for contest and lesson exercises. Hidden data never reaches the result.
func judgeCodeTests(ctx context.Context, judge Judge0Client, req dto.ContestCodeRequest, problemID uuid.UUID, tests []dto.ContestCodeTest, points, timeLimit, memoryLimit int, submit bool) (*dto.ContestCodeResult, error) {
	languageID, ok := CodeLanguageID(req.Language)
	if !ok || len(tests) == 0 {
		return nil, invalidField("language", "Ngôn ngữ hoặc test không hợp lệ.")
	}
	ctx, cancel := context.WithTimeout(ctx, judgeRequestBudget(len(tests), timeLimit))
	defer cancel()
	result := &dto.ContestCodeResult{ProblemID: problemID, Language: req.Language, MaxScore: points, Total: len(tests), Status: "ACCEPTED", Tests: []dto.ContestCodeTestResult{}, CreatedAt: time.Now()}
	perTest := judgeTestBudget(judgeCPUSeconds(timeLimit))
	timedOut := false
	for i, t := range tests {
		// After a time-limited test, a run that no longer fits the request budget is not started:
		// the remaining tests count as time limit instead of turning the whole run into an outage.
		if timedOut {
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < perTest {
				markRemainingTests(result, tests, i, "TIME_LIMIT", "")
				break
			}
		}
		judged, err := judgeOneTest(ctx, judge, createJudge0Request(req.Code, languageID, t.Input, t.ExpectedOutput, timeLimit, memoryLimit*1024))
		if err != nil {
			if timedOut && ctx.Err() != nil {
				markRemainingTests(result, tests, i, "TIME_LIMIT", "")
				break
			}
			return nil, err
		}
		// Judge0 omits an empty expected_output. Still grade programs whose expected stdout is empty.
		if submit && t.ExpectedOutput == "" && judged.Status.ID == 3 && strings.TrimSpace(judged.Stdout) != "" {
			judged.Status.ID = 4
		}
		verdict := codeVerdictOf(judged)
		timedOut = timedOut || verdict == "TIME_LIMIT"
		if verdict == "ACCEPTED" {
			result.Passed++
		} else if result.Status == "ACCEPTED" {
			result.Status = verdict
		}
		test := dto.ContestCodeTestResult{Number: i + 1, Hidden: t.Hidden, Status: verdict}
		seconds, _ := strconv.ParseFloat(judged.Time, 64)
		test.ExecutionTime = int(seconds * 1000)
		if !t.Hidden {
			test.Input = clipJudgeText(t.Input)
			test.Output = clipJudgeText(judged.Stdout)
			test.Expected = t.ExpectedOutput
			test.Error = clipJudgeText(judged.CompileOutput + judged.Stderr)
		}
		result.Tests = append(result.Tests, test)
		if test.ExecutionTime > result.ExecutionTime {
			result.ExecutionTime = test.ExecutionTime
		}
		if judged.Memory > result.MemoryUsed {
			result.MemoryUsed = judged.Memory
		}
		// Compilation does not depend on stdin. Do not compile the same broken source again.
		if judged.Status.ID == 6 {
			markRemainingTests(result, tests, i+1, "COMPILATION_ERROR", clipJudgeText(judged.CompileOutput))
			break
		}
	}
	if submit {
		result.Score = points * result.Passed / result.Total
	}
	return result, nil
}

// markRemainingTests records tests[from:] as not run, with the given status (and error on public tests).
func markRemainingTests(result *dto.ContestCodeResult, tests []dto.ContestCodeTest, from int, status, publicError string) {
	for j := from; j < len(tests); j++ {
		rest := dto.ContestCodeTestResult{Number: j + 1, Hidden: tests[j].Hidden, Status: status}
		if !rest.Hidden {
			rest.Error = publicError
		}
		result.Tests = append(result.Tests, rest)
	}
}
