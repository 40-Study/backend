package service

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Fixture cho test Postgres THẬT của các route phụ huynh mới (lớp, chi tiết bài tập, insight, gợi ý khoá).
type parentChildWorld struct {
	*parentLinkFixture
	parent, child, other, teacher model.User
	svc                           *ParentChildService
}

// parentChildNow: "bây giờ" cố định của test — thứ Tư 25/11/2026 10:00 giờ Việt Nam.
var parentChildNow = time.Date(2026, 11, 25, 10, 0, 0, 0, sessionDayZone)

func newParentChildWorld(t *testing.T) *parentChildWorld {
	t.Helper()
	pf := newParentLinkFixture(t)
	w := &parentChildWorld{parentLinkFixture: pf,
		parent: pf.user("p", "PARENT"), child: pf.user("c", "STUDENT"), other: pf.user("o", "STUDENT"), teacher: pf.user("t", "TEACHER")}
	w.svc = NewParentChildService(repository.NewParentStudentRepository(pf.db), repository.NewParentChildReadRepository(pf.db),
		repository.NewSubmissionRepository(pf.db))
	w.svc.now = func() time.Time { return parentChildNow }
	return w
}

// link tạo liên kết active; grades/attendance bật quyền tương ứng (progress luôn bật).
func (w *parentChildWorld) link(grades, attendance bool) {
	w.t.Helper()
	rel := model.ParentStudentRelation{ParentUserID: w.parent.ID, StudentUserID: w.child.ID, Status: model.ParentStudentStatusActive,
		CanViewProgress: true, CanViewGrades: grades, CanViewAttendance: attendance}
	w.must(w.db.Create(&rel).Error)
	// default:true của GORM bỏ qua giá trị false khi Create.
	w.must(w.db.Model(&rel).Updates(map[string]interface{}{"can_view_grades": grades, "can_view_attendance": attendance}).Error)
}

func (w *parentChildWorld) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// class tạo lớp do w.teacher dạy chính; enrol != "" thì ghi danh con với trạng thái đó.
func (w *parentChildWorld) class(name, enrol string, courseID *uuid.UUID) model.Class {
	w.t.Helper()
	c := model.Class{Name: name, Status: "active", CourseID: courseID}
	w.must(w.db.Create(&c).Error)
	w.must(w.db.Create(&model.TeacherClass{TeacherID: w.teacher.ID, ClassID: c.ID, Role: "primary"}).Error)
	if enrol != "" {
		w.must(w.db.Create(&model.StudentClass{StudentID: w.child.ID, ClassID: c.ID, Status: enrol}).Error)
	}
	return c
}

func (w *parentChildWorld) assignment(c model.Class, title string, end *time.Time, published bool) model.Assignment {
	w.t.Helper()
	a := model.Assignment{Title: title, Description: "Đề bài " + title, Language: pq.StringArray{"python"}, Type: "homework",
		ClassID: &c.ID, IsPublished: published, EndTime: end, StarterCode: "STARTER_SECRET"}
	w.must(w.db.Create(&a).Error)
	if !published {
		w.must(w.db.Model(&a).Update("is_published", false).Error)
	}
	return a
}

func (w *parentChildWorld) submit(a model.Assignment, verdict model.SubmissionVerdict, at time.Time) {
	w.t.Helper()
	s := model.Submission{AssignmentID: a.ID, UserID: w.child.ID, Language: "python", Code: "CHILD_CODE_SECRET", Verdict: verdict, TotalTestCases: 2}
	s.CreatedAt = at
	w.must(w.db.Create(&s).Error)
}

func (w *parentChildWorld) grade(c model.Class, a *model.Assignment, score, max int64, at time.Time) {
	w.t.Helper()
	feedback := "Làm tốt"
	g := model.Grade{StudentID: w.child.ID, ClassID: c.ID, GradeType: model.GradeAssignment, Title: "Điểm", GradedBy: w.teacher.ID,
		Score: decimal.NewFromInt(score), MaxScore: decimal.NewFromInt(max), GradedAt: at, Feedback: &feedback, IsFinal: true}
	if a != nil {
		g.AssignmentID, g.Title = &a.ID, a.Title
	}
	w.must(w.db.Create(&g).Error)
}

// session tạo buổi học ngày `day` (giờ Việt Nam); status != "" thì điểm danh con với trạng thái đó.
func (w *parentChildWorld) session(c model.Class, n int, day time.Time, attendance model.AttendanceStatus) model.ClassSession {
	w.t.Helper()
	sess := model.ClassSession{ClassID: c.ID, SessionNumber: n, Date: day, StartTime: "19:00", EndTime: "20:30", Status: model.SessionCompleted}
	w.must(w.db.Create(&sess).Error)
	if attendance != "" {
		w.must(w.db.Create(&model.SessionAttendance{SessionID: sess.ID, StudentID: w.child.ID, Status: attendance}).Error)
	}
	return sess
}

func ictDay(month time.Month, day int) time.Time {
	return time.Date(2026, month, day, 0, 0, 0, 0, sessionDayZone)
}

// wantKnown khẳng định err là lỗi nghiệp vụ đúng HTTP status (và mã, nếu code khác rỗng).
func wantKnown(t *testing.T, err error, status int, code string) {
	t.Helper()
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("muốn lỗi nghiệp vụ %d %s, nhận %v", status, code, err)
	}
	if known.Status != status || (code != "" && known.Code != code) {
		t.Fatalf("muốn %d %s, nhận %d %s (%s)", status, code, known.Status, known.Code, known.Message)
	}
}
