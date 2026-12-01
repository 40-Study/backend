package service

import (
	"fmt"
	"time"

	"study.com/v1/internal/model"
)

var (
	// ErrAssignmentDeadlinePassed: after end_time (+ grace period) on an assignment without late submission.
	ErrAssignmentDeadlinePassed = cerr(409, "ASSIGNMENT_DEADLINE_PASSED", "Bài tập đã quá hạn nộp.")
	// ErrAssignmentJudgeBusy: the student's previous code submission to this assignment is still being graded.
	ErrAssignmentJudgeBusy = cerr(409, "JUDGE_BUSY", "Bài nộp trước đang được chấm. Chờ kết quả trước khi nộp tiếp.")
	// ErrAssignmentSubmitNoTestCases: a student submits code to a code assignment that has no test case.
	ErrAssignmentSubmitNoTestCases = cerr(400, "ASSIGNMENT_NO_TEST_CASES", "Bài tập này chưa có test để chấm. Hãy báo giáo viên.")
	// ErrAssignmentNoTestCases: a code assignment cannot be published, or stay published, without test cases.
	ErrAssignmentNoTestCases = cerr(400, "ASSIGNMENT_NO_TEST_CASES", "Bài tập lập trình cần ít nhất một test case trước khi công bố.")
)

// Defaults of the late-submission settings when a create request omits them.
const (
	defaultLatePenaltyPercent = 10
	defaultMaxLateDays        = 3
	defaultGracePeriodMinutes = 15
)

// applyLateSettings sets the late-submission settings that are not nil (0 included) on a,
// rejecting values outside 0..100 % and negative days/minutes.
func applyLateSettings(a *model.Assignment, allow *bool, penalty, maxDays, graceMinutes *int) error {
	switch {
	case penalty != nil && (*penalty < 0 || *penalty > 100):
		return invalidField("late_penalty_percent", "Phạt nộp muộn phải từ 0 đến 100 % mỗi ngày.")
	case maxDays != nil && (*maxDays < 0 || *maxDays > 365):
		return invalidField("max_late_days", "Số ngày được nộp muộn phải từ 0 đến 365.")
	case graceMinutes != nil && (*graceMinutes < 0 || *graceMinutes > 10080):
		return invalidField("grace_period_minutes", "Thời gian ân hạn phải từ 0 đến 10080 phút.")
	}
	if allow != nil {
		a.AllowLateSubmission = *allow
	}
	if penalty != nil {
		a.LatePenaltyPercent = *penalty
	}
	if maxDays != nil {
		a.MaxLateDays = *maxDays
	}
	if graceMinutes != nil {
		a.GracePeriodMinutes = *graceMinutes
	}
	return nil
}

// errAssignmentLateWindowClosed: after end_time + max_late_days on an assignment that accepts late work.
func errAssignmentLateWindowClosed(maxLateDays int) error {
	return cerr(409, "ASSIGNMENT_LATE_WINDOW_CLOSED", fmt.Sprintf("Đã hết thời gian nộp muộn (tối đa %d ngày sau hạn nộp).", maxLateDays))
}

// assignmentLateness decides whether a submission made at now is accepted and how late it is.
//   - No end_time, or now <= end_time + grace_period_minutes: on time.
//   - Later and allow_late_submission is off: ErrAssignmentDeadlinePassed.
//   - Later than end_time + max_late_days (when max_late_days > 0): ASSIGNMENT_LATE_WINDOW_CLOSED.
//   - Otherwise late; every started day after end_time costs late_penalty_percent, capped at 100.
func assignmentLateness(a *model.Assignment, now time.Time) (late bool, penaltyPercent int, err error) {
	if a.EndTime == nil {
		return false, 0, nil
	}
	grace := time.Duration(max(a.GracePeriodMinutes, 0)) * time.Minute
	if !now.After(a.EndTime.Add(grace)) {
		return false, 0, nil
	}
	if !a.AllowLateSubmission {
		return false, 0, ErrAssignmentDeadlinePassed
	}
	const day = 24 * time.Hour
	over := now.Sub(*a.EndTime)
	if a.MaxLateDays > 0 && over > time.Duration(a.MaxLateDays)*day {
		return false, 0, errAssignmentLateWindowClosed(a.MaxLateDays)
	}
	lateDays := int((over + day - 1) / day)
	return true, min(max(lateDays*a.LatePenaltyPercent, 0), 100), nil
}

// assignmentNeedsTestCases: a code assignment (at least one language the judge runs, no multiple
// choice or essay) is graded only against its test cases, so it needs at least one.
func assignmentNeedsTestCases(languages []string) bool {
	code := false
	for _, l := range languages {
		if isNonJudgeSubmissionLanguage(l) {
			return false
		}
		if codeLanguageJudgeable(l) {
			code = true
		}
	}
	return code
}
