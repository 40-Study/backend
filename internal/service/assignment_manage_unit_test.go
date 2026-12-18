package service

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestSplitTodo_BadgeExcludesDueSoonAndDrafts(t *testing.T) {
	now := time.Now()
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	rows := []repository.ManagedAssignmentRow{
		{ID: uuid.New(), IsPublished: true, Status: "open", EndTime: at(5 * time.Hour), AwaitingCount: 2},                     // chờ chốt + sắp hạn
		{ID: uuid.New(), IsPublished: true, Status: "past_due", EndTime: at(-time.Hour), UnresolvedMissingCount: 3},           // quá hạn
		{ID: uuid.New(), IsPublished: true, Status: "past_due", EndTime: at(-20 * 24 * time.Hour), UnresolvedMissingCount: 3}, // quá cửa sổ 14 ngày
		{ID: uuid.New(), IsPublished: true, Status: "open", EndTime: at(72 * time.Hour), JudgeErrorCount: 1},                  // kẹt
		{ID: uuid.New(), IsPublished: false, Status: "draft", EndTime: at(-time.Hour), UnresolvedMissingCount: 3},             // nháp: không quá hạn
		{ID: uuid.New(), IsPublished: true, Status: "closed", EndTime: at(3 * time.Hour), ClosedAt: at(-time.Minute)},         // đóng: không sắp hạn
	}
	b := splitTodo(rows, now)
	if len(b.awaiting) != 1 || len(b.overdue) != 1 || len(b.stuck) != 1 || len(b.dueSoon) != 1 || len(b.unpublished) != 1 {
		t.Fatalf("nhóm: awaiting=%d overdue=%d stuck=%d dueSoon=%d unpublished=%d", len(b.awaiting), len(b.overdue), len(b.stuck), len(b.dueSoon), len(b.unpublished))
	}
	if got := todoBadge(2, b); got != 5 {
		t.Fatalf("badge=%d, muốn 5 (2 gia hạn + 1 chờ chốt + 1 quá hạn + 1 kẹt)", got)
	}
}

func TestQualityWarnings(t *testing.T) {
	st := &dto.AssignmentStatsDTO{GradedCount: 10, AcceptedRate: 20, CompileErrorCount: 4,
		MostFailedTests: []dto.FailedTestDTO{{Number: 3, RunCount: 10, FailRate: 80}}}
	st.Assignment.Kind = "code"
	codes := map[string]bool{}
	for _, w := range qualityWarnings(st) {
		codes[w.Code] = true
	}
	if !codes["LOW_ACCEPTED_RATE"] || !codes["TEST_HOTSPOT"] || !codes["MANY_COMPILE_ERRORS"] {
		t.Fatalf("cảnh báo: %v", codes)
	}
	st.GradedCount = 4 // mẫu quá nhỏ
	if w := qualityWarnings(st); len(w) != 0 {
		t.Fatalf("mẫu nhỏ vẫn cảnh báo: %v", w)
	}
}

func TestFinalizeSkipReason(t *testing.T) {
	score, total := 80, 2
	accepted, wrong := string(model.VerdictAccepted), string(model.VerdictWrongAnswer)
	row := func(v string) repository.RosterRow {
		return repository.RosterRow{Verdict: &v, Score: &score, TotalTestCases: &total}
	}
	gradeID, text := uuid.New(), "text"
	essayGraded := repository.RosterRow{Language: &text, GradeID: &gradeID, Score: &score}
	essayNoScore := repository.RosterRow{Language: &text, GradeID: &gradeID}
	cases := []struct {
		row         repository.RosterRow
		state, mode string
		want        string
	}{
		{row(accepted), RosterAwaiting, "accepted", ""},
		{row(wrong), RosterAwaiting, "accepted", "not_accepted"},
		{row(wrong), RosterAwaiting, "auto_graded", ""},
		{row(accepted), RosterFinalized, "accepted", "already_final"},
		{row(accepted), RosterNeedsManualGrading, "auto_graded", "not_auto_graded"},
		{row(accepted), RosterJudging, "auto_graded", "not_graded_yet"},
		{essayGraded, RosterAwaiting, "accepted", ""},
		{essayGraded, RosterAwaiting, "auto_graded", ""},
		{essayNoScore, RosterAwaiting, "accepted", ""},
		{essayNoScore, RosterNeedsManualGrading, "accepted", "not_auto_graded"},
		{repository.RosterRow{}, RosterNotSubmitted, "accepted", "no_submission"},
	}
	for i, c := range cases {
		if got := finalizeSkipReason(c.row, c.state, c.mode); got != c.want {
			t.Errorf("case %d: %q, muốn %q", i, got, c.want)
		}
	}
}

// zero_grade_allowed của danh sách / việc cần làm dùng đúng luật của POST /assignments/:id/zero-grades (zeroGradeBlocked).
func TestZeroGradeAllowedForRow_Matrix(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	const day = 24 * time.Hour
	cases := []struct {
		name string
		row  repository.ManagedAssignmentRow
		want bool
	}{
		{"chưa công bố dù quá hạn", repository.ManagedAssignmentRow{EndTime: at(-10 * day)}, false},
		{"không có hạn, chưa đóng", repository.ManagedAssignmentRow{IsPublished: true}, false},
		{"không có hạn, đã đóng sớm", repository.ManagedAssignmentRow{IsPublished: true, ClosedAt: at(-time.Minute)}, true},
		{"hẹn đóng ở tương lai", repository.ManagedAssignmentRow{IsPublished: true, ClosedAt: at(time.Hour)}, false},
		{"còn trong hạn", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(time.Hour)}, false},
		{"quá hạn nhưng còn ân hạn", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-10 * time.Minute), GracePeriodMinutes: 15}, false},
		{"quá hạn + ân hạn, không cho muộn", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-20 * time.Minute), GracePeriodMinutes: 15}, true},
		{"cho muộn 3 ngày, mới quá 2 ngày", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-2 * day), AllowLateSubmission: true, MaxLateDays: 3}, false},
		{"cho muộn 3 ngày, đã quá 4 ngày", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-4 * day), AllowLateSubmission: true, MaxLateDays: 3}, true},
		{"cho muộn không giới hạn, chưa đóng", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-30 * day), AllowLateSubmission: true}, false},
		{"cho muộn không giới hạn, đã đóng", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-30 * day), AllowLateSubmission: true, ClosedAt: at(-time.Minute)}, true},
		{"cho muộn còn hạn muộn nhưng đã đóng sớm", repository.ManagedAssignmentRow{IsPublished: true, EndTime: at(-day), AllowLateSubmission: true, MaxLateDays: 3, ClosedAt: at(-time.Minute)}, true},
	}
	for _, c := range cases {
		if got := zeroGradeAllowedForRow(c.row, now); got != c.want {
			t.Errorf("%s: zero_grade_allowed=%v, muốn %v", c.name, got, c.want)
		}
		it := toTeacherAssignmentItem(c.row, now)
		if it.ZeroGradeAllowed != c.want || it.AllowLateSubmission != c.row.AllowLateSubmission || it.GracePeriodMinutes != c.row.GracePeriodMinutes {
			t.Errorf("%s: item=%+v", c.name, it)
		}
		if (c.row.MaxLateDays > 0) != (it.MaxLateDays != nil) || (it.MaxLateDays != nil && *it.MaxLateDays != c.row.MaxLateDays) {
			t.Errorf("%s: max_late_days=%v, cột=%d", c.name, it.MaxLateDays, c.row.MaxLateDays)
		}
	}
	// Cùng mã lỗi với endpoint cho 0 điểm.
	if err := zeroGradeBlocked(&model.Assignment{EndTime: at(-day)}, now); err != errManageNotPublished {
		t.Errorf("chưa công bố: %v", err)
	}
	if err := zeroGradeBlocked(&model.Assignment{IsPublished: true, EndTime: at(time.Hour)}, now); err != errAssignmentNotOverdue {
		t.Errorf("còn hạn: %v", err)
	}
}

func TestRosterState_EssayWithManualGrade(t *testing.T) {
	text, py, verdict := "text", "python", string(model.VerdictPending)
	sub, gid, yes, no := uuid.New(), uuid.New(), true, false
	base := func(lang *string) repository.RosterRow {
		return repository.RosterRow{SubmissionID: &sub, Language: lang, Verdict: &verdict}
	}
	withGrade := func(r repository.RosterRow, final, autoZero *bool) repository.RosterRow {
		r.GradeID, r.GradeIsFinal, r.GradeAutoZero = &gid, final, autoZero
		return r
	}
	cases := []struct {
		name string
		row  repository.RosterRow
		want string
	}{
		{"tự luận chưa chấm", base(&text), RosterNeedsManualGrading},
		{"tự luận đã chấm tay chưa chốt", withGrade(base(&text), &no, &no), RosterAwaiting},
		{"tự luận chỉ có điểm 0 tự động", withGrade(base(&text), &no, &yes), RosterNeedsManualGrading},
		{"tự luận đã chốt", withGrade(base(&text), &yes, &no), RosterFinalized},
		{"code đang chấm dù có điểm nhập tay", withGrade(base(&py), &no, &no), RosterJudging},
	}
	for _, c := range cases {
		if got := rosterState(c.row, time.Now().Add(-time.Hour)); got != c.want {
			t.Errorf("%s: %q, muốn %q", c.name, got, c.want)
		}
	}
}

func TestIsManualOnlyRow(t *testing.T) {
	text, py := "text", "python"
	for _, c := range []struct {
		lang *string
		want bool
	}{{&text, true}, {&py, false}, {nil, false}} {
		if got := isManualOnlyRow(repository.RosterRow{Language: c.lang}); got != c.want {
			t.Errorf("language=%v: %v, muốn %v", c.lang, got, c.want)
		}
	}
}
