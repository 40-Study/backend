package service

// Bài tự luận giảng viên đã chấm tay (điểm chưa chốt) phải hiện "chờ chốt" và chốt được bằng FinalizeGrades (giữ nguyên điểm).

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestAssignmentManage_EssayManualGradeIsFinalizable(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()
	now := time.Now()
	a := e.assignment(t, model.Assignment{Title: "Tự luận", IsPublished: true, EndTime: tptr(now.Add(-time.Hour)), Language: []string{"text"}})
	for _, u := range []model.User{e.s1, e.s2, e.s3} {
		sub := e.submission(t, a, u, model.VerdictPending, 0, 0, 0, now.Add(-2*time.Hour))
		if err := e.f.db.Model(&sub).Update("language", "text").Error; err != nil {
			t.Fatal(err)
		}
	}
	// s1: đã chấm tay, chưa chốt. s2: chưa chấm. s3: chỉ có điểm 0 tự động (Cho 0 điểm) -> vẫn cần chấm tay.
	manual := model.Grade{StudentID: e.s1.ID, ClassID: e.class.ID, AssignmentID: &a.ID, GradeType: model.GradeAssignment, Title: "Bài tập: Tự luận",
		Score: decimal.NewFromInt(8), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: e.owner.ID, GradedAt: now}
	mustCreate(t, e.f.db, &manual)
	zero := model.Grade{StudentID: e.s3.ID, ClassID: e.class.ID, AssignmentID: &a.ID, GradeType: model.GradeAssignment, Title: "Bài tập: Tự luận",
		Score: decimal.Zero, MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: e.owner.ID, GradedAt: now, AutoZeroAt: &now}
	mustCreate(t, e.f.db, &zero)

	roster, err := e.svc.Roster(ctx, a.ID, e.owner.ID, false, "", 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, r := range roster.Items {
		states[r.StudentID.String()] = r.State
	}
	if states[e.s1.ID.String()] != RosterAwaiting || states[e.s2.ID.String()] != RosterNeedsManualGrading || states[e.s3.ID.String()] != RosterNeedsManualGrading {
		t.Fatalf("trạng thái roster: %v", states)
	}
	if roster.Counts[RosterAwaiting] != 1 || roster.Counts[RosterNeedsManualGrading] != 2 {
		t.Errorf("counts: %v", roster.Counts)
	}

	// Số liệu gộp của danh sách bài khớp với roster.
	stats, err := e.svc.Stats(ctx, a.ID, e.owner.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if stats.AwaitingFinalization != 1 {
		t.Errorf("stats awaiting=%d, muốn 1", stats.AwaitingFinalization)
	}
	rows, _, err := repository.NewAssignmentManageRepository(e.f.db).ListManagedAssignments(ctx, e.owner.ID, now, now, []string{"python"},
		repository.ManagedAssignmentFilter{AssignmentIDs: []uuid.UUID{a.ID}})
	if err != nil || len(rows) != 1 {
		t.Fatalf("danh sách bài: rows=%d err=%v", len(rows), err)
	}
	if rows[0].AwaitingCount != 1 || rows[0].ManualCount != 2 {
		t.Errorf("danh sách bài: awaiting=%d manual=%d, muốn 1 và 2", rows[0].AwaitingCount, rows[0].ManualCount)
	}

	ids := []string{e.s1.ID.String(), e.s2.ID.String()}
	preview, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{StudentIDs: ids, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Finalized != 1 || preview.KeptManual != 1 || len(preview.Skipped) != 1 || preview.Skipped[0].StudentID != e.s2.ID || preview.Skipped[0].Reason != "not_auto_graded" {
		t.Fatalf("xem trước: %+v", preview)
	}
	res, err := e.svc.FinalizeGrades(ctx, a.ID, e.owner.ID, false, dto.FinalizeAssignmentGradesDTO{StudentIDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finalized != 1 || res.KeptManual != 1 {
		t.Fatalf("chốt: %+v", res)
	}
	gs := e.gradesOf(t, a)
	if len(gs[e.s1.ID]) != 1 || !gs[e.s1.ID][0].IsFinal || !gs[e.s1.ID][0].Score.Equal(decimal.NewFromInt(8)) {
		t.Errorf("s1 phải giữ điểm 8 và được chốt: %+v", gs[e.s1.ID])
	}
	if len(gs[e.s2.ID]) != 0 {
		t.Errorf("s2 chưa chấm không được tạo điểm: %+v", gs[e.s2.ID])
	}
}
