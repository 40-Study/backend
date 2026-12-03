package service

// Buổi lẻ/buổi bù không được trùng giờ một buổi lặp tuần CHƯA sinh thành class_sessions (thời khoá biểu vẫn vẽ buổi đó):
// trước đây chỉ buổi đã sinh được xét nên học viên thấy hai khối chồng nhau và job chỉ mở phòng cho buổi lẻ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestOneOffSessionRejectsUngeneratedWeeklyOccurrence_Postgres(t *testing.T) {
	f, _ := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db),
		repository.NewCourseRepository(f.db), nil, nil)
	// Lịch lặp thứ Ba 19:00-21:00 (04/03/2031 là thứ Ba), chưa sinh buổi nào.
	from := time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)
	weekly := model.ClassSchedule{ClassID: f.classID, DayOfWeek: int(time.Tuesday), StartTime: "19:00", EndTime: "21:00",
		IsActive: true, EffectiveFrom: from}
	mustCreate(t, f.db, &weekly)
	create := func(date, start, end string) error {
		_, err := sched.CreateSession(ctx, f.classID, f.teacher, false, dto.CreateClassSessionDTO{Date: date, StartTime: start, EndTime: end, Topic: "Buổi bù"})
		return err
	}

	if err := create("2031-03-04", "19:30", "20:30"); !errors.Is(err, ErrSessionOverlap) {
		t.Fatalf("trùng buổi lặp tuần chưa sinh: muốn ErrSessionOverlap, có %v", err)
	}
	if err := create("2031-03-04", "21:00", "22:00"); err != nil {
		t.Fatalf("liền sau buổi lặp tuần (21:00) không trùng: %v", err)
	}
	if err := create("2031-03-05", "19:30", "20:30"); err != nil {
		t.Fatalf("thứ Tư không có buổi lặp: %v", err)
	}
	if err := create("2031-02-25", "19:30", "20:30"); err != nil {
		t.Fatalf("trước ngày lịch lặp có hiệu lực: %v", err)
	}

	// Buổi lặp của ngày 11/03 đã sinh rồi bị huỷ: ngày đó trống, buổi bù vào được.
	cancelled := model.ClassSession{ClassID: f.classID, ScheduleID: &weekly.ID, SessionNumber: 50,
		Date: time.Date(2031, 3, 11, 0, 0, 0, 0, sessionDayZone), StartTime: "19:00", EndTime: "21:00", Status: model.SessionCancelled}
	mustCreate(t, f.db, &cancelled)
	if err := create("2031-03-11", "19:30", "20:30"); err != nil {
		t.Fatalf("buổi lặp đã huỷ không chiếm giờ: %v", err)
	}

	// Lịch đã tắt không còn buổi ma.
	if err := f.db.Model(&model.ClassSchedule{}).Where("id = ?", weekly.ID).Update("is_active", false).Error; err != nil {
		t.Fatal(err)
	}
	if err := create("2031-03-18", "19:30", "20:30"); err != nil {
		t.Fatalf("lịch lặp đã tắt: %v", err)
	}
}

// Lịch lặp của lớp đã lưu trữ (hoặc đã qua end_date) của cùng giảng viên không chặn buổi bù ở lớp khác.
func TestOneOffSessionIgnoresWeeklySlotsOfInactiveClasses_Postgres(t *testing.T) {
	f, _ := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db),
		repository.NewCourseRepository(f.db), nil, nil)
	from := time.Date(2031, 3, 1, 0, 0, 0, 0, time.UTC)
	ended := time.Date(2031, 3, 2, 0, 0, 0, 0, time.UTC)
	other := func(status string, end *time.Time) model.Class {
		c := model.Class{Name: "Lớp cũ " + status, Status: status, EndDate: end}
		mustCreate(t, f.db, &c)
		mustCreate(t, f.db, &model.TeacherClass{TeacherID: f.teacher, ClassID: c.ID})
		mustCreate(t, f.db, &model.ClassSchedule{ClassID: c.ID, DayOfWeek: int(time.Tuesday), StartTime: "19:00", EndTime: "21:00",
			IsActive: true, EffectiveFrom: from})
		return c
	}
	other("archived", nil)
	other("draft", nil)
	other("active", &ended)
	if _, err := sched.CreateSession(ctx, f.classID, f.teacher, false, dto.CreateClassSessionDTO{Date: "2031-03-04", StartTime: "19:30", EndTime: "20:30"}); err != nil {
		t.Fatalf("lịch của lớp lưu trữ/nháp/đã kết thúc không được chặn: %v", err)
	}
	other("active", nil)
	if _, err := sched.CreateSession(ctx, f.classID, f.teacher, false, dto.CreateClassSessionDTO{Date: "2031-03-11", StartTime: "19:30", EndTime: "20:30"}); !errors.Is(err, ErrSessionOverlap) {
		t.Fatalf("lớp khác đang hoạt động của cùng giảng viên vẫn chặn: muốn ErrSessionOverlap, có %v", err)
	}
}
