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
		{repository.RosterRow{}, RosterNotSubmitted, "accepted", "no_submission"},
	}
	for i, c := range cases {
		if got := finalizeSkipReason(c.row, c.state, c.mode); got != c.want {
			t.Errorf("case %d: %q, muốn %q", i, got, c.want)
		}
	}
}
