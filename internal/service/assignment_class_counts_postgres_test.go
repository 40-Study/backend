package service

// GET /classes/:classId/assignments: người quản lý lớp nhận student_count / submitted_count / needs_grading_count trên
// từng dòng (một truy vấn gộp); học viên không nhận số liệu của bạn cùng lớp.

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestAssignmentGetByClass_SubmissionAndGradingCounts_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher := f.user("counts-teacher")
	s1, s2, s3, dropped, outsider := f.user("counts-s1"), f.user("counts-s2"), f.user("counts-s3"), f.user("counts-dropped"), f.user("counts-outsider")
	class := model.Class{Name: "QA counts", Status: "active", CreatedBy: &teacher.ID}
	other := model.Class{Name: "QA counts other", Status: "active", CreatedBy: &teacher.ID}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &other)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"})
	for _, sc := range []model.StudentClass{
		{StudentID: s1.ID, ClassID: class.ID, Status: "active"},
		{StudentID: s2.ID, ClassID: class.ID, Status: "active"},
		{StudentID: s3.ID, ClassID: class.ID, Status: "active"},
		{StudentID: dropped.ID, ClassID: class.ID, Status: "dropped"},
	} {
		sc := sc
		mustCreate(t, f.db, &sc)
	}
	newAssignment := func(title string) model.Assignment {
		a := model.Assignment{ClassID: &class.ID, Type: "homework", Title: "QA counts " + title, Description: "d", Language: []string{"python"}, IsPublished: true}
		mustCreate(t, f.db, &a)
		return a
	}
	submit := func(a model.Assignment, u model.User) {
		mustCreate(t, f.db, &model.Submission{AssignmentID: a.ID, UserID: u.ID, Language: "python", Code: "print(1)"})
	}
	grade := func(a model.Assignment, u model.User, classID uuid.UUID) *model.Grade {
		g := &model.Grade{StudentID: u.ID, ClassID: classID, AssignmentID: &a.ID, GradeType: model.GradeAssignment, Title: "QA",
			Score: decimal.NewFromInt(8), MaxScore: decimal.NewFromInt(10), GradedBy: teacher.ID}
		mustCreate(t, f.db, g)
		return g
	}

	graded, empty := newAssignment("graded"), newAssignment("empty")
	submit(graded, s1)
	submit(graded, s1) // nộp lại: vẫn một học viên đã nộp
	grade(graded, s1, class.ID)
	submit(graded, s2)
	grade(graded, s2, other.ID) // điểm ở sổ lớp khác không tính là đã chấm ở lớp này
	submit(graded, s3)
	deleted := grade(graded, s3, class.ID)
	if err := f.db.Delete(deleted).Error; err != nil { // điểm đã xoá không tính
		t.Fatal(err)
	}
	submit(graded, dropped)  // đã nghỉ lớp: không tính
	submit(graded, outsider) // không thuộc lớp: không tính

	classRepo := repository.NewClassRepository(f.db)
	svc := NewAssignmentService(repository.NewAssignmentRepository(f.db), repository.NewTestCaseRepository(f.db),
		repository.NewSubmissionRepository(f.db), classRepo, nil)
	svc.SetOrgAccess(NewClassOrgAccess(classRepo, repository.NewCourseRepository(f.db), nil))

	res, err := svc.GetByClass(ctx, teacher.ID, false, class.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	want := map[uuid.UUID][3]int64{graded.ID: {3, 3, 2}, empty.ID: {3, 0, 0}} // student, submitted, needs grading
	if len(res.Data) != len(want) {
		t.Fatalf("có %d bài, muốn %d", len(res.Data), len(want))
	}
	for _, row := range res.Data {
		w := want[row.ID]
		if row.StudentCount == nil || row.SubmittedCount == nil || row.NeedsGradingCount == nil {
			t.Fatalf("bài %s thiếu số liệu: %+v", row.Title, row)
		}
		got := [3]int64{*row.StudentCount, *row.SubmittedCount, *row.NeedsGradingCount}
		if got != w {
			t.Errorf("bài %s: student/submitted/needs_grading = %v, muốn %v", row.Title, got, w)
		}
	}

	// Học viên trong lớp: không thấy số liệu của lớp.
	res, err = svc.GetByClass(ctx, s1.ID, false, class.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range res.Data {
		if row.StudentCount != nil || row.SubmittedCount != nil || row.NeedsGradingCount != nil {
			t.Errorf("học viên thấy số liệu lớp ở bài %s: %+v", row.Title, row)
		}
	}
}
