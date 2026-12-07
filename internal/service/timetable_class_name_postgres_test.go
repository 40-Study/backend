package service

// Mọi mục thời khoá biểu mang tên lớp (và tên khoá nếu lớp gắn khoá), kể cả buổi cụ thể, buổi dạy thay và
// GET /classes/:id/timetable; lớp đã xoá mềm không lọt vào thời khoá biểu với class_name rỗng (Postgres thật).

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestTimetableEntriesAlwaysCarryClassName_Postgres(t *testing.T) {
	e := newTimetableOrgEnv(t)
	db, ctx := e.f.db, context.Background()
	day := time.Date(2031, 3, 4, 0, 0, 0, 0, sessionDayZone)

	// Buổi cụ thể (bù/một lần) của lớp tổ chức, và một lớp đã xoá mềm có lịch lặp, buổi và buổi dạy thay.
	mustCreate(t, db, &model.ClassSession{ClassID: e.orgClass.ID, SessionNumber: 1, Date: day, StartTime: "08:00", EndTime: "09:00", Status: model.SessionScheduled})
	gone := model.Class{Name: "QA-lop-da-xoa", Status: "active"}
	mustCreate(t, db, &gone)
	mustCreate(t, db, &model.TeacherClass{TeacherID: e.coTeacher.ID, ClassID: gone.ID, Role: "primary"})
	if _, err := e.svc.CreateSchedule(ctx, gone.ID, e.coTeacher.ID, false, dto.CreateClassScheduleDTO{
		DayOfWeek: intPtr(3), StartTime: "10:00", EndTime: "11:00", EffectiveFrom: "2031-01-01", EffectiveUntil: "2031-12-31"}); err != nil {
		t.Fatal(err)
	}
	mustCreate(t, db, &model.ClassSession{ClassID: gone.ID, SessionNumber: 1, Date: day, StartTime: "10:00", EndTime: "11:00", Status: model.SessionScheduled})
	other := e.stranger
	subClass := model.Class{Name: "QA-lop-day-thay-da-xoa", Status: "active"}
	mustCreate(t, db, &subClass)
	mustCreate(t, db, &model.TeacherClass{TeacherID: other.ID, ClassID: subClass.ID, Role: "primary"})
	mustCreate(t, db, &model.ClassSession{ClassID: subClass.ID, SessionNumber: 1, Date: day, StartTime: "13:00", EndTime: "14:00",
		Status: model.SessionScheduled, SubstituteTeacherID: &e.coTeacher.ID})
	for _, id := range []uuid.UUID{gone.ID, subClass.ID} {
		if err := db.Delete(&model.Class{}, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
	}

	got, err := e.svc.GetMyTimetableWithSessions(ctx, e.coTeacher.ID, "TEACHER", day.AddDate(0, 0, -3), day.AddDate(0, 0, 3), dto.TimetableOrgFilter{})
	if err != nil {
		t.Fatal(err)
	}
	sawSession := false
	for _, en := range got.Entries {
		if en.ClassID == gone.ID || en.ClassID == subClass.ID {
			t.Fatalf("lớp đã xoá không được lọt vào thời khoá biểu: %+v", en)
		}
		if en.ClassName == "" {
			t.Fatalf("mục thiếu class_name: %+v", en)
		}
		if en.ClassID == e.orgClass.ID {
			if en.ClassName != e.orgClass.Name || en.CourseName == nil || *en.CourseName != e.course.Title {
				t.Fatalf("mục lớp tổ chức phải có tên lớp %q và tên khoá %q: %+v", e.orgClass.Name, e.course.Title, en)
			}
			sawSession = sawSession || en.SessionID != nil
		}
	}
	if !sawSession {
		t.Fatal("thiếu buổi cụ thể của lớp tổ chức")
	}

	// GET /classes/:id/timetable từng không preload lớp nên class_name rỗng.
	ct, err := e.svc.GetClassTimetable(ctx, e.orgClass.ID, e.coTeacher.ID, false)
	if err != nil || len(ct.Entries) == 0 {
		t.Fatalf("thời khoá biểu lớp: %+v, %v", ct, err)
	}
	for _, en := range ct.Entries {
		if en.ClassName != e.orgClass.Name {
			t.Fatalf("GET /classes/:id/timetable phải có class_name: %+v", en)
		}
	}
}
