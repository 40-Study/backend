package service

// Điểm chưa chốt (is_final = false) không được lộ cho học viên / phụ huynh qua mọi đường đọc; chốt điểm báo học viên và
// phụ huynh được xem điểm đúng một lần. Postgres thật, schema tạm riêng.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

type gradeVisibilityEnv struct {
	w      *parentChildWorld
	class  model.Class
	grades *GradeService
	ctx    context.Context
}

func newGradeVisibilityEnv(t *testing.T, parentCanViewGrades bool) *gradeVisibilityEnv {
	t.Helper()
	w := newParentChildWorld(t)
	w.link(parentCanViewGrades, false)
	e := &gradeVisibilityEnv{w: w, class: w.class("Lớp điểm", "active", nil), ctx: context.Background()}
	notifier := NewNotificationService(repository.NewNotificationRepository(w.db), socket.NewNotifier(socket.NewHub()))
	e.grades = NewGradeService(repository.NewGradeRepository(w.db), repository.NewClassRepository(w.db), repository.NewCourseRepository(w.db), nil, nil).
		WithGradeNotifier(NewGradePublishNotifier(notifier, NewParentActivityNotifier(repository.NewParentStudentRepository(w.db),
			repository.NewUserRepository(w.db), notifier)))
	return e
}

func (e *gradeVisibilityEnv) draft(title string) *dto.GradeResponseDTO {
	e.w.t.Helper()
	g, err := e.grades.CreateGrade(e.ctx, e.class.ID, e.w.teacher.ID, dto.CreateGradeDTO{
		StudentID: e.w.child.ID.String(), GradeType: "midterm", Title: title, Score: gradeF64(8.5), MaxScore: 10})
	if err != nil {
		e.w.t.Fatalf("tạo điểm nháp: %v", err)
	}
	return g
}

// visible: số điểm học viên thấy qua từng đường đọc (cùng thứ tự: /me/grades, /me/grades/class, lớp theo studentId, phụ huynh).
func (e *gradeVisibilityEnv) visible() (me, meClass, byStudent, parent, parentClass int) {
	t := e.w.t
	t.Helper()
	g1, err := e.grades.GetMyGrades(e.ctx, e.w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	g2, err := e.grades.GetMyGradesByClass(e.ctx, e.w.child.ID, e.class.ID)
	if err != nil {
		t.Fatal(err)
	}
	g3, err := e.grades.GetStudentGrades(e.ctx, e.class.ID, e.w.child.ID, e.w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	dash := NewParentDashboardService(repository.NewParentStudentRepository(e.w.db), repository.NewUserRepository(e.w.db),
		repository.NewEnrollmentRepository(e.w.db), repository.NewGradeRepository(e.w.db), nil, nil, nil)
	g4, err := dash.GetChildGrades(e.ctx, e.w.parent.ID, e.w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	cls, err := e.w.svc.GetChildClass(e.ctx, e.w.parent.ID, e.w.child.ID, e.class.ID)
	if err != nil {
		t.Fatal(err)
	}
	return len(g1), len(g2), len(g3), len(g4.Grades), len(cls.Grades)
}

func (e *gradeVisibilityEnv) expectVisible(want int, msg string) {
	e.w.t.Helper()
	me, meClass, byStudent, parent, parentClass := e.visible()
	if me != want || meClass != want || byStudent != want || parent != want || parentClass != want {
		e.w.t.Fatalf("%s: /me/grades=%d, /me/grades/class=%d, theo studentId=%d, phụ huynh=%d, lớp của con=%d; muốn %d",
			msg, me, meClass, byStudent, parent, parentClass, want)
	}
}

func TestGradeVisibility_DraftHiddenFromStudentAndParentUntilFinal(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	g := e.draft("Giữa kỳ")
	e.expectVisible(0, "điểm chưa chốt")

	// Giảng viên của lớp vẫn thấy điểm nháp qua cùng đường đọc theo studentId.
	teacherView, err := e.grades.GetStudentGrades(e.ctx, e.class.ID, e.w.child.ID, e.w.teacher.ID)
	if err != nil || len(teacherView) != 1 {
		t.Fatalf("giảng viên phải thấy điểm nháp: %v err=%v", teacherView, err)
	}
	e.expectNotified(0, 0)

	final := true
	if _, err := e.grades.UpdateGrade(e.ctx, g.ID, e.w.teacher.ID, dto.UpdateGradeDTO{IsFinal: &final}); err != nil {
		t.Fatal(err)
	}
	e.expectVisible(1, "điểm đã chốt")
}

func TestGradeVisibility_AutoZeroHiddenUntilFinalized(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	a := e.w.assignment(e.class, "Bài code", nil, true)
	in := AssignmentFinalizeInput{AssignmentID: a.ID, Title: assignmentGradeTitle(a.Title), GradeType: model.GradeAssignment}
	in.Rows = []AssignmentFinalizeRow{{StudentID: e.w.child.ID}}
	zero, err := e.grades.SetAssignmentZeroGrades(e.ctx, e.class.ID, e.w.teacher.ID, in)
	if err != nil || len(zero.Affected) != 1 {
		t.Fatalf("cho 0 điểm: %+v err=%v", zero, err)
	}
	e.expectVisible(0, "điểm 0 tự động chưa chốt")
}

func TestGradeVisibility_FinalizeAssignmentNotifiesStudentAndParentOnce(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	a := e.w.assignment(e.class, "Bài code", nil, true)
	in := AssignmentFinalizeInput{AssignmentID: a.ID, Title: assignmentGradeTitle(a.Title), GradeType: model.GradeAssignment,
		Rows: []AssignmentFinalizeRow{{StudentID: e.w.child.ID, SubmissionID: uuid.New(), Score: 80}}}

	in.DryRun = true
	if _, err := e.grades.FinalizeAssignmentGrades(e.ctx, e.class.ID, e.w.teacher.ID, in); err != nil {
		t.Fatal(err)
	}
	e.expectNotified(0, 0)

	in.DryRun = false
	if _, err := e.grades.FinalizeAssignmentGrades(e.ctx, e.class.ID, e.w.teacher.ID, in); err != nil {
		t.Fatal(err)
	}
	e.expectVisible(1, "sau khi chốt bài")
	e.expectNotified(1, 1)

	// Chốt lại: học viên đã có điểm đã chốt -> bỏ qua, không báo lần hai.
	if _, err := e.grades.FinalizeAssignmentGrades(e.ctx, e.class.ID, e.w.teacher.ID, in); err != nil {
		t.Fatal(err)
	}
	e.expectNotified(1, 1)
}

func TestGradeVisibility_PutGradeFinalNotifiesOnlyOnTransition(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	g := e.draft("Cuối kỳ")
	final := true
	for i := 0; i < 2; i++ {
		if _, err := e.grades.UpdateGrade(e.ctx, g.ID, e.w.teacher.ID, dto.UpdateGradeDTO{IsFinal: &final}); err != nil {
			t.Fatal(err)
		}
	}
	e.expectNotified(1, 1)
	if n := e.countFor(e.w.child.ID, model.NotificationTypeGradePublished); n != 1 {
		t.Fatalf("học viên nhận %d thông báo grade_published, muốn 1", n)
	}
	if n := e.countFor(e.w.parent.ID, model.NotificationTypeChildGradePublished); n != 1 {
		t.Fatalf("phụ huynh nhận %d thông báo child_grade_published, muốn 1", n)
	}
}

func TestGradeVisibility_ParentWithoutGradePermissionNotNotified(t *testing.T) {
	e := newGradeVisibilityEnv(t, false)
	g := e.draft("Giữa kỳ")
	final := true
	if _, err := e.grades.UpdateGrade(e.ctx, g.ID, e.w.teacher.ID, dto.UpdateGradeDTO{IsFinal: &final}); err != nil {
		t.Fatal(err)
	}
	e.expectNotified(1, 0)
}

func (e *gradeVisibilityEnv) countFor(userID uuid.UUID, typ string) int {
	e.w.t.Helper()
	var n int64
	e.w.must(e.w.db.Table("notifications").Where("user_id = ? AND notification_type = ?", userID, typ).Count(&n).Error)
	return int(n)
}

func (e *gradeVisibilityEnv) expectNotified(student, parent int) {
	e.w.t.Helper()
	if n := e.countFor(e.w.child.ID, model.NotificationTypeGradePublished); n != student {
		e.w.t.Fatalf("thông báo học viên = %d, muốn %d", n, student)
	}
	if n := e.countFor(e.w.parent.ID, model.NotificationTypeChildGradePublished); n != parent {
		e.w.t.Fatalf("thông báo phụ huynh = %d, muốn %d", n, parent)
	}
}

func TestGradeVisibility_ParentAssignmentDetailHidesDraftGrade(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	a := e.w.assignment(e.class, "Bài tự luận", nil, true)
	g, err := e.grades.CreateGrade(e.ctx, e.class.ID, e.w.teacher.ID, dto.CreateGradeDTO{
		StudentID: e.w.child.ID.String(), GradeType: "assignment", Title: "Bài tự luận", Score: gradeF64(8.5), MaxScore: 10,
		Feedback: "Làm tốt", AssignmentID: a.ID.String()})
	if err != nil {
		t.Fatal(err)
	}
	repo := repository.NewParentChildReadRepository(e.w.db)
	draft, err := repo.LatestChildGradeForAssignment(e.ctx, e.w.child.ID, a.ID)
	if err != nil || draft != nil {
		t.Fatalf("điểm nháp lộ ra ở chi tiết bài của con: %+v err=%v", draft, err)
	}
	final := true
	if _, err := e.grades.UpdateGrade(e.ctx, g.ID, e.w.teacher.ID, dto.UpdateGradeDTO{IsFinal: &final}); err != nil {
		t.Fatal(err)
	}
	done, err := repo.LatestChildGradeForAssignment(e.ctx, e.w.child.ID, a.ID)
	if err != nil || done == nil || done.ID != g.ID {
		t.Fatalf("điểm đã chốt phải hiện: %+v err=%v", done, err)
	}
}

func TestGradeVisibility_ClosingGradebookFinalizesDraftsAndNotifiesOnce(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	e.draft("Giữa kỳ") // nháp chưa chốt từng dòng
	other := e.w.user("c2", "STUDENT")
	e.w.must(e.w.db.Create(&model.StudentClass{StudentID: other.ID, ClassID: e.class.ID, Status: "dropped"}).Error)
	e.w.must(e.w.db.Create(&model.Grade{StudentID: other.ID, ClassID: e.class.ID, GradeType: model.GradeOther, Title: "Đã rời lớp",
		GradedBy: e.w.teacher.ID, Score: decimal.NewFromInt(5), MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1)}).Error)
	e.expectVisible(0, "trước khi đóng sổ")

	if err := e.grades.FinalizeFinalGrades(e.ctx, e.class.ID, e.w.teacher.ID); err != nil {
		t.Fatal(err)
	}
	e.expectVisible(1, "sau khi đóng sổ điểm lớp")
	e.expectNotified(1, 1)
	var left model.Grade
	e.w.must(e.w.db.First(&left, "student_id = ?", other.ID).Error)
	if left.IsFinal {
		t.Fatal("điểm của học viên đã rời lớp không được chốt")
	}
}

// Dòng KeepManualOnly (bài tự luận) chỉ chốt khi trong khoá lớp còn điểm giảng viên nhập: điểm bị xoá hoặc thay bằng 0 tự động
// sau lúc đọc roster thì bỏ qua, không tạo điểm 0 đã chốt và không báo học viên / phụ huynh.
func TestGradeVisibility_FinalizeKeepManualOnlySkipsMissingOrAutoZeroGrade(t *testing.T) {
	e := newGradeVisibilityEnv(t, true)
	a := e.w.assignment(e.class, "Bài tự luận", nil, true)
	in := AssignmentFinalizeInput{AssignmentID: a.ID, Title: assignmentGradeTitle(a.Title), GradeType: model.GradeAssignment,
		Rows: []AssignmentFinalizeRow{{StudentID: e.w.child.ID, SubmissionID: uuid.New(), KeepManualOnly: true}}}
	gradesOf := func() []model.Grade {
		var gs []model.Grade
		if err := e.w.db.Where("assignment_id = ? AND student_id = ?", a.ID, e.w.child.ID).Find(&gs).Error; err != nil {
			t.Fatal(err)
		}
		return gs
	}
	wantSkipped := func(res *dto.AssignmentFinalizeResultDTO, msg string) {
		t.Helper()
		if res.Finalized != 0 || len(res.Skipped) != 1 || res.Skipped[0].Reason != "not_auto_graded" {
			t.Fatalf("%s: %+v", msg, res)
		}
	}

	// Điểm đã bị xoá: không tạo điểm.
	res, err := e.grades.FinalizeAssignmentGrades(e.ctx, e.class.ID, e.w.teacher.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	wantSkipped(res, "không có điểm")
	if len(gradesOf()) != 0 {
		t.Fatalf("không được tạo điểm: %+v", gradesOf())
	}

	// Chỉ còn điểm 0 tự động: giữ nguyên, không chốt.
	now := time.Now()
	zero := model.Grade{StudentID: e.w.child.ID, ClassID: e.class.ID, AssignmentID: &a.ID, GradeType: model.GradeAssignment, Title: in.Title,
		Score: decimal.Zero, MaxScore: decimal.NewFromInt(10), Weight: decimal.NewFromInt(1), GradedBy: e.w.teacher.ID, GradedAt: now, AutoZeroAt: &now}
	mustCreate(t, e.w.db, &zero)
	res, err = e.grades.FinalizeAssignmentGrades(e.ctx, e.class.ID, e.w.teacher.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	wantSkipped(res, "điểm 0 tự động")
	if gs := gradesOf(); len(gs) != 1 || gs[0].IsFinal || gs[0].AutoZeroAt == nil {
		t.Fatalf("điểm 0 tự động phải giữ nguyên: %+v", gs)
	}
	e.expectNotified(0, 0)

	// Giảng viên nhập điểm (xoá dấu 0 tự động): chốt giữ nguyên điểm.
	if err := e.w.db.Model(&zero).Updates(map[string]any{"auto_zero_at": nil, "score": decimal.NewFromInt(7)}).Error; err != nil {
		t.Fatal(err)
	}
	res, err = e.grades.FinalizeAssignmentGrades(e.ctx, e.class.ID, e.w.teacher.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if res.KeptManual != 1 || res.Finalized != 1 || len(res.Skipped) != 0 {
		t.Fatalf("điểm nhập tay: %+v", res)
	}
	if gs := gradesOf(); len(gs) != 1 || !gs[0].IsFinal || !gs[0].Score.Equal(decimal.NewFromInt(7)) {
		t.Fatalf("phải giữ điểm 7 và chốt: %+v", gs)
	}
	e.expectNotified(1, 1)
}
