package service

import (
	"context"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// pending_assignments của GET /enrollments?status=active nghĩa là "chưa làm": bài đã nộp (kể cả đang chờ chấm hoặc bị chấm
// sai) không còn được đếm; bài nộp đã xoá mềm thì như chưa nộp. Đi cả hai đường: bài theo lớp và bài theo phiên của lớp.
func TestPendingAssignments_BaiDaNopKhongConTinhLaChuaLam(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	me, other, teacher := f.user("me"), f.user("other"), f.user("teacher")
	course := f.course(teacher)
	af := &assignmentsFx{t: t, db: f.db, child: me}
	class := af.class("Lớp có khoá", "active")
	if err := f.db.Model(&class).Update("course_id", course.ID).Error; err != nil {
		t.Fatal(err)
	}

	unsubmitted := af.assignment(class, "chua-nop", nil, true)
	af.assignment(class, "ban-nhap", nil, false)
	waiting := af.assignment(class, "da-nop-cho-cham", nil, true)
	af.submit(me.ID, waiting, model.VerdictPending, 0, 0)
	wrong := af.assignment(class, "da-nop-bi-sai", nil, true)
	af.submit(me.ID, wrong, model.VerdictWrongAnswer, 1, 4)
	accepted := af.assignment(class, "da-nop-dung", nil, true)
	af.submit(me.ID, accepted, model.VerdictAccepted, 4, 4)
	otherOnly := af.assignment(class, "nguoi-khac-nop", nil, true)
	af.submit(other.ID, otherOnly, model.VerdictAccepted, 4, 4)
	deletedSub := af.assignment(class, "bai-nop-da-xoa", nil, true)
	af.submit(me.ID, deletedSub, model.VerdictPending, 0, 0)
	if err := f.db.Where("assignment_id = ?", deletedSub.ID).Delete(&model.Submission{}).Error; err != nil {
		t.Fatal(err)
	}

	session := model.LivestreamSession{Title: "s", HostID: teacher.ID, ClassID: class.ID, RoomName: "pending-" + uuid.NewString()[:8]}
	if err := f.db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	live := func(title string) model.Assignment {
		a := model.Assignment{Title: title, Description: "d", Language: pq.StringArray{"python"}, SessionID: &session.ID, IsPublished: true}
		if err := f.db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
		return a
	}
	liveOpen := live("phien-chua-nop")
	liveDone := live("phien-da-nop")
	af.submit(me.ID, liveDone, model.VerdictPending, 0, 0)

	got, err := repository.NewEnrollmentRepository(f.db).GetPendingAssignmentsByCourseIDs(ctx, me.ID, []uuid.UUID{course.ID})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, p := range got[course.ID] {
		titles = append(titles, p.Title)
	}
	sort.Strings(titles)
	want := []string{deletedSub.Title, unsubmitted.Title, otherOnly.Title, liveOpen.Title}
	sort.Strings(want)
	if len(titles) != len(want) {
		t.Fatalf("pending = %v, muốn %v", titles, want)
	}
	for i := range want {
		if titles[i] != want[i] {
			t.Fatalf("pending = %v, muốn %v", titles, want)
		}
	}
}

// GET /me/assignments: mỗi bài mang class_name và course_id (bài theo lớp lấy lớp trực tiếp; bài theo phiên lấy lớp của
// phiên, khoá ưu tiên course_id của phiên). Lớp không gắn khoá thì course_id vắng, không bịa.
func TestGetMineAssignments_CoTenLopVaKhoa(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	me, teacher := f.user("me"), f.user("teacher")
	courseA, courseB := f.course(teacher), f.course(teacher)
	af := &assignmentsFx{t: t, db: f.db, child: me}

	withCourse := af.class("Lớp A", "active")
	if err := f.db.Model(&withCourse).Update("course_id", courseA.ID).Error; err != nil {
		t.Fatal(err)
	}
	noCourse := af.class("Lớp không khoá", "active")
	af.assignment(withCourse, "hw-lop-a", nil, true)
	af.assignment(noCourse, "hw-khong-khoa", nil, true)

	mkSession := func(courseID *uuid.UUID) model.LivestreamSession {
		s := model.LivestreamSession{Title: "s", HostID: teacher.ID, ClassID: withCourse.ID, CourseID: courseID, RoomName: "mine-" + uuid.NewString()[:8]}
		if err := f.db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		return s
	}
	for title, s := range map[string]model.LivestreamSession{"live-khoa-cua-lop": mkSession(nil), "live-khoa-cua-phien": mkSession(&courseB.ID)} {
		a := model.Assignment{Title: title, Description: "d", Language: pq.StringArray{"python"}, SessionID: &s.ID, IsPublished: true}
		if err := f.db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}

	svc := NewAssignmentService(repository.NewAssignmentRepository(f.db), repository.NewTestCaseRepository(f.db),
		repository.NewSubmissionRepository(f.db), repository.NewClassRepository(f.db), nil)
	page, err := svc.GetMine(ctx, me.ID, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	type ctxWant struct {
		class  string
		course *uuid.UUID
	}
	want := map[string]ctxWant{
		"hw-lop-a":            {withCourse.Name, &courseA.ID},
		"hw-khong-khoa":       {noCourse.Name, nil},
		"live-khoa-cua-lop":   {withCourse.Name, &courseA.ID},
		"live-khoa-cua-phien": {withCourse.Name, &courseB.ID},
	}
	if len(page.Data) != len(want) {
		t.Fatalf("GetMine trả %d bài, muốn %d", len(page.Data), len(want))
	}
	for _, d := range page.Data {
		w, ok := want[d.Title]
		if !ok {
			t.Fatalf("bài lạ %q", d.Title)
		}
		if d.ClassName == nil || *d.ClassName != w.class {
			t.Errorf("%s: class_name=%v, muốn %q", d.Title, d.ClassName, w.class)
		}
		if (w.course == nil) != (d.CourseID == nil) || (w.course != nil && *d.CourseID != *w.course) {
			t.Errorf("%s: course_id=%v, muốn %v", d.Title, d.CourseID, w.course)
		}
	}
}
