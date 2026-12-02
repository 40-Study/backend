package service

// Danh sách của học viên (GET /me/assignments, GET /livestream) mang tên lớp và tên khoá của từng mục để web hiện mục
// thuộc lớp nào: khoá riêng của buổi live được ưu tiên hơn khoá của lớp, lớp không gắn khoá và khoá đã xoá mềm thì
// course_name vắng; phiên của lớp đã xoá mềm không còn trong danh sách của học viên (Postgres thật).

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestStudentListsCarryClassAndCourseNames_Postgres(t *testing.T) {
	w := newParentChildWorld(t)
	ctx := context.Background()
	course := func(title string) model.Course {
		c := model.Course{InstructorID: w.teacher.ID, Title: title, Slug: "sl-" + uuid.NewString(), Price: decimal.NewFromInt(0), Status: model.CourseStatusPublished}
		w.must(w.db.Create(&c).Error)
		return c
	}
	classCourse, liveCourse, goneCourse := course("QA-khoa-cua-lop"), course("QA-khoa-cua-buoi"), course("QA-khoa-da-xoa")
	withCourse := w.class("QA-lop-co-khoa", "active", &classCourse.ID)
	noCourse := w.class("QA-lop-khong-khoa", "active", nil)
	courseGone := w.class("QA-lop-khoa-da-xoa", "active", &goneCourse.ID)
	w.must(w.db.Delete(&model.Course{}, "id = ?", goneCourse.ID).Error)
	classGone := w.class("QA-lop-da-xoa", "active", &classCourse.ID)

	at := time.Now().Add(48 * time.Hour)
	live := func(title string, classID uuid.UUID, courseID *uuid.UUID) model.LivestreamSession {
		s := model.LivestreamSession{Title: title, HostID: w.teacher.ID, ClassID: classID, CourseID: courseID, RoomName: "sl-" + uuid.NewString(),
			Status: model.LivestreamStatusScheduled, ScheduledAt: &at}
		w.must(w.db.Create(&s).Error)
		return s
	}
	liveOwn := live("QA-live-khoa-rieng", withCourse.ID, &liveCourse.ID)
	liveNoCourse := live("QA-live-lop-khong-khoa", noCourse.ID, nil)
	liveCourseGone := live("QA-live-khoa-da-xoa", courseGone.ID, nil)
	liveClassGone := live("QA-live-lop-da-xoa", classGone.ID, nil)
	w.must(w.db.Delete(&model.Class{}, "id = ?", classGone.ID).Error)

	type want struct{ class, course string }
	check := func(kind string, raw []byte, className, courseName *string, exp want) {
		t.Helper()
		got := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		if got(className) != exp.class || got(courseName) != exp.course {
			t.Fatalf("%s: muốn lớp %q khoá %q, có %s", kind, exp.class, exp.course, raw)
		}
		if exp.course == "" && strings.Contains(string(raw), "course_name") {
			t.Fatalf("%s: course_name phải vắng khỏi JSON: %s", kind, raw)
		}
	}

	// GET /livestream (học viên).
	lives := NewLivestreamService(repository.NewLivestreamRepository(w.db), nil, nil, nil, nil, nil, nil, nil, nil, nil)
	list, err := lives.GetAll(ctx, w.child.ID, false, 1, 50, "", nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantLive := map[uuid.UUID]want{
		liveOwn.ID:        {withCourse.Name, liveCourse.Title},
		liveNoCourse.ID:   {noCourse.Name, ""},
		liveCourseGone.ID: {courseGone.Name, ""},
	}
	for _, it := range list.Data {
		if it.ID == liveClassGone.ID {
			t.Fatalf("phiên của lớp đã xoá không được hiện với học viên: %+v", it)
		}
		exp, ok := wantLive[it.ID]
		if !ok {
			continue
		}
		raw, _ := json.Marshal(it)
		check("livestream", raw, it.ClassName, it.CourseName, exp)
		delete(wantLive, it.ID)
	}
	if len(wantLive) != 0 {
		t.Fatalf("thiếu buổi trong danh sách: %v", wantLive)
	}

	// GET /me/assignments: bài theo lớp lấy khoá của lớp; bài theo buổi live lấy khoá riêng của buổi.
	byClass := w.assignment(withCourse, "QA-bai-lop", nil, true)
	byNoCourse := w.assignment(noCourse, "QA-bai-lop-khong-khoa", nil, true)
	bySession := model.Assignment{Title: "QA-bai-buoi", Description: "d", Language: pq.StringArray{"python"}, Type: "homework", SessionID: &liveOwn.ID, IsPublished: true}
	w.must(w.db.Create(&bySession).Error)
	asg := NewAssignmentService(repository.NewAssignmentRepository(w.db), nil, nil, nil, nil)
	mine, err := asg.GetMine(ctx, w.child.ID, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	wantAsg := map[uuid.UUID]want{
		byClass.ID:    {withCourse.Name, classCourse.Title},
		byNoCourse.ID: {noCourse.Name, ""},
		bySession.ID:  {withCourse.Name, liveCourse.Title},
	}
	for _, it := range mine.Data {
		exp, ok := wantAsg[it.ID]
		if !ok {
			continue
		}
		raw, _ := json.Marshal(it)
		check("assignment", raw, it.ClassName, it.CourseName, exp)
		delete(wantAsg, it.ID)
	}
	if len(wantAsg) != 0 {
		t.Fatalf("thiếu bài trong danh sách: %v", wantAsg)
	}
}
