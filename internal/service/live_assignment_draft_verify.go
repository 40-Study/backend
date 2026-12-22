package service

// Chạy thử lời giải mẫu của AI trên từng test của bản nháp bài code. Mô hình tự tính expected_output thường sai, nên một
// bản nháp chỉ được lưu khi lời giải mẫu qua hết test (hoặc không kiểm được: thiếu lời giải / máy chấm bận — thẻ sẽ cảnh
// báo). Lệch test nào thì trả lại input/expected/actual để AI sửa. Lời giải mẫu không bao giờ được lưu.

import (
	"context"
	"strings"
	"sync"
	"time"
)

const (
	liveVerifyParallel = 4
	liveVerifyBudget   = 45 * time.Second
	liveVerifyShown    = 300
)

type LiveDraftMismatch struct {
	Test     int    `json:"test"`
	Input    string `json:"input"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
}

type LiveDraftVerification struct {
	Status     string              `json:"status"`
	Passed     int                 `json:"passed"`
	Total      int                 `json:"total"`
	Mismatches []LiveDraftMismatch `json:"mismatches,omitempty"`
}

func clipShown(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if r := []rune(s); len(r) > liveVerifyShown {
		return string(r[:liveVerifyShown]) + "…"
	}
	return s
}

// normalizeJudgeOutput: bỏ khoảng trắng cuối dòng và dòng trống cuối, như máy chấm so kết quả.
func normalizeJudgeOutput(s string) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n \t"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.Join(lines, "\n")
}

// verifyLiveDraft chạy lời giải mẫu trên mọi test (tối đa 4 job song song, tổng 45 s).
func verifyLiveDraft(ctx context.Context, judge Judge0Client, d *LiveAssignmentDraft, sol *LiveDraftSolution) LiveDraftVerification {
	v := LiveDraftVerification{Status: LiveDraftVerifySkip, Total: len(d.TestCases)}
	if sol == nil || strings.TrimSpace(sol.SourceCode) == "" {
		return v
	}
	if judge == nil {
		v.Status = LiveDraftVerifyJudge
		return v
	}
	languageID, ok := CodeLanguageID(sol.Language)
	if !ok || !liveDraftLanguages[strings.ToLower(strings.TrimSpace(sol.Language))] {
		v.Status = LiveDraftVerifySkip
		return v
	}
	ctx, cancel := context.WithTimeout(ctx, liveVerifyBudget)
	defer cancel()

	type outcome struct {
		passed   bool
		mismatch *LiveDraftMismatch
		err      error
	}
	results := make([]outcome, len(d.TestCases))
	sem := make(chan struct{}, liveVerifyParallel)
	var wg sync.WaitGroup
	for i, tc := range d.TestCases {
		wg.Add(1)
		go func(i int, tc LiveDraftTest) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			// expected_output để trống: tự so ở đây để luôn có stdout thật mà trả lại cho AI.
			res, err := judgeOneTest(ctx, judge, createJudge0Request(sol.SourceCode, languageID, tc.Input, "", d.TimeLimitSec, d.MemoryLimitMB*1024))
			if err != nil {
				results[i] = outcome{err: err}
				return
			}
			status := assignmentVerdictOf(res).String()
			if res.Status.ID == 3 && normalizeJudgeOutput(res.Stdout) == normalizeJudgeOutput(tc.ExpectedOutput) {
				results[i] = outcome{passed: true}
				return
			}
			if res.Status.ID == 3 {
				status = "wrong_answer"
			}
			results[i] = outcome{mismatch: &LiveDraftMismatch{Test: i + 1, Input: clipShown(tc.Input), Expected: clipShown(tc.ExpectedOutput),
				Actual: clipShown(res.Stdout), Status: status, Error: clipShown(res.CompileOutput + res.Stderr)}}
		}(i, tc)
	}
	wg.Wait()
	for _, r := range results {
		switch {
		case r.err != nil:
			// Máy chấm không trả lời (ErrJudgeUnavailable hoặc hết thời gian): không kết luận gì về test.
			return LiveDraftVerification{Status: LiveDraftVerifyJudge, Total: v.Total}
		case r.passed:
			v.Passed++
		default:
			v.Mismatches = append(v.Mismatches, *r.mismatch)
		}
	}
	if len(v.Mismatches) > 0 {
		v.Status = LiveDraftVerifyFailed
	} else {
		v.Status = LiveDraftVerifyPassed
	}
	return v
}
