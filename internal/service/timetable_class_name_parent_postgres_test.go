package service

// Thời khoá biểu phụ huynh xem của con (lịch lặp + buổi live) mang tên lớp, tên khoá chỉ khi lớp gắn khoá (lớp không
// khoá thì course_name bị bỏ khỏi JSON), lớp đã lưu trữ không còn (Discord bug-report); mục của lớp đã xoá (vd đọc từ cache cũ) bị bỏ.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestParentChildTimetableCarriesClassAndCourseNames_Postgres(t *testing.T) {
	w := newParentChildWorld(t)
	w.link(true, true)
	ctx := context.Background()
	dash := NewParentDashboardService(repository.NewParentStudentRepository(w.db), repository.NewUserRepository(w.db),
		repository.NewEnrollmentRepository(w.db), nil, repository.NewScheduleRepository(w.db), repository.NewSubmissionRepository(w.db), nil)

	course := model.Course{InstructorID: w.teacher.ID, Title: "QA-khoa-co-ten", Slug: "tt-" + uuid.NewString(), Price: decimal.NewFromInt(0), Status: model.CourseStatusPublished}
	w.must(w.db.Create(&course).Error)
	w.must(w.db.Model(&course).Update("delivery_mode", model.CourseDeliveryModeCohort).Error)
	w.must(w.db.Create(&model.Enrollment{UserID: w.child.ID, CourseID: course.ID}).Error)
	withCourse := w.class("QA-lop-co-khoa", "active", &course.ID)
	noCourse := w.class("QA-lop-khong-khoa", "active", nil)
	archived := w.class("QA-lop-luu-tru", "active", nil)
	w.must(w.db.Model(&archived).Update("status", "archived").Error)
	for _, c := range []model.Class{withCourse, noCourse, archived} {
		w.must(w.db.Create(&model.ClassSchedule{ClassID: c.ID, DayOfWeek: 2, StartTime: "08:00", EndTime: "09:00", IsActive: true,
			EffectiveFrom: time.Now().AddDate(0, -1, 0)}).Error)
	}
	at, end := time.Now().Add(48*time.Hour), time.Now().Add(49*time.Hour)
	live := model.LivestreamSession{Title: "QA-buoi-live", HostID: w.teacher.ID, ClassID: withCourse.ID, RoomName: "tt-" + uuid.NewString(),
		Status: model.LivestreamStatusScheduled, ScheduledAt: &at, ScheduledEndAt: &end}
	w.must(w.db.Create(&live).Error)

	got, err := dash.GetChildTimetable(ctx, w.parent.ID, w.child.ID)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uuid.UUID]int{}
	sawLive := false
	for _, en := range got.Entries {
		seen[en.ClassID]++
		raw, _ := json.Marshal(en)
		switch en.ClassID {
		case withCourse.ID:
			if en.ClassName != withCourse.Name || en.CourseName == nil || *en.CourseName != course.Title {
				t.Fatalf("mục lớp có khoá phải có tên lớp và tên khoá: %+v", en)
			}
			sawLive = sawLive || (en.SessionID != nil && *en.SessionID == live.ID)
		case noCourse.ID:
			if en.ClassName == "" || en.CourseName != nil || strings.Contains(string(raw), "course_name") {
				t.Fatalf("lớp không gắn khoá: có class_name, không có course_name: %s", raw)
			}
		default:
			t.Fatalf("mục lạ: %s", raw)
		}
	}
	if !sawLive {
		t.Fatal("thiếu buổi live của lớp có khoá, hoặc buổi live không mang tên lớp/khoá")
	}
	if seen[noCourse.ID] != 1 || seen[archived.ID] != 0 {
		t.Fatalf("lớp không khoá phải còn, lớp lưu trữ phải bị bỏ khỏi thời khoá biểu: %v", seen)
	}
}

// Mục đọc từ cache thời khoá biểu (15 phút) có thể thuộc lớp đã bị xoá sau khi cache được ghi: phần annotate bỏ chúng
// thay vì trả class_name rỗng, giữ nguyên thứ tự các mục còn lại.
func TestAnnotateTimetableDropsEntriesOfDeletedClasses_Postgres(t *testing.T) {
	w := newParentChildWorld(t)
	keep1 := w.class("QA-giu-1", "", nil)
	gone := w.class("QA-da-xoa", "", nil)
	keep2 := w.class("QA-giu-2", "", nil)
	w.must(w.db.Model(&keep2).Update("status", "archived").Error)
	w.must(w.db.Delete(&model.Class{}, "id = ?", gone.ID).Error)

	in := []dto.TimetableEntryDTO{{ClassID: keep1.ID}, {ClassID: gone.ID}, {ClassID: keep2.ID}, {ClassID: gone.ID}}
	out, err := annotateTimetableClassInfo(context.Background(), repository.NewScheduleRepository(w.db), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].ClassID != keep1.ID || out[1].ClassID != keep2.ID ||
		out[0].ClassName != keep1.Name || out[1].ClassName != keep2.Name {
		t.Fatalf("chỉ giữ mục của lớp còn (kể cả lưu trữ), đúng thứ tự, có tên: %+v", out)
	}
}
