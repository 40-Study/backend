package service

// Bài tự luận (ngôn ngữ nộp "text", bài không có ngôn ngữ lập trình) được đếm như mọi bài nộp khác: cả số liệu của lớp
// (submitted_count của GET /classes/:classId/assignments) lẫn tổng của GET /submissions/assignment/:id mà bảng giao bài trong
// phòng live dùng cho thẻ "N bài nộp".

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestEssayAssignment_SubmissionsAreCounted_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher := f.user("essay-teacher")
	s1, s2, s3 := f.user("essay-s1"), f.user("essay-s2"), f.user("essay-s3")
	class := model.Class{Name: "QA essay counts", Status: "active", CreatedBy: &teacher.ID}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"})
	for _, u := range []model.User{s1, s2, s3} {
		mustCreate(t, f.db, &model.StudentClass{StudentID: u.ID, ClassID: class.ID, Status: "active"})
	}
	essay := model.Assignment{
		ClassID: &class.ID, Type: "homework", Title: "QA essay counts", Description: "d", Language: []string{},
		StarterCode: `{"type":"essay","minWords":10,"maxWords":200}`, IsPublished: true,
	}
	mustCreate(t, f.db, &essay)
	for _, u := range []model.User{s1, s2} {
		mustCreate(t, f.db, &model.Submission{AssignmentID: essay.ID, UserID: u.ID, Language: "text", Code: "<p>Bài làm</p>"})
	}

	list, total, err := repository.NewSubmissionRepository(f.db).GetByAssignment(ctx, essay.ID, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(list) != 1 {
		t.Fatalf("GetByAssignment: total=%d len=%d, muốn total=2 len=1 (page_size=1)", total, len(list))
	}

	counts, err := repository.NewAssignmentRepository(f.db).ClassAssignmentCounts(ctx, class.ID, []uuid.UUID{essay.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got := counts[essay.ID]; got.StudentCount != 3 || got.SubmittedCount != 2 {
		t.Fatalf("ClassAssignmentCounts: %+v, muốn 3 học viên / 2 đã nộp", got)
	}
}
