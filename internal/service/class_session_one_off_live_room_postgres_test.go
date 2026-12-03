package service

// Buổi học lẻ/buổi bù giảng viên thêm từ lịch giảng dạy (POST /classes/:classId/sessions, Postgres thật): là buổi học
// thật của lớp nên job phòng live tự gắn và mở phòng từ T-15, học viên thấy phòng trên thời khoá biểu và vào được.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestOneOffClassSessionGetsAutoRoomAndStudentJoins_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	// Học viên thấy lịch lớp khi khoá học theo lớp (cohort) và có ghi danh khoá, như lớp thật.
	var class model.Class
	if err := f.db.First(&class, "id = ?", f.classID).Error; err != nil || class.CourseID == nil {
		t.Fatalf("lớp fixture phải gắn khoá: %v", err)
	}
	courseID := *class.CourseID
	if err := f.db.Model(&model.Course{}).Where("id = ?", courseID).Update("delivery_mode", "cohort").Error; err != nil {
		t.Fatal(err)
	}
	mustCreate(t, f.db, &model.Enrollment{UserID: f.student, CourseID: courseID})
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db),
		repository.NewCourseRepository(f.db), nil, nil)

	created, err := sched.CreateSession(ctx, f.classID, f.teacher, false, dto.CreateClassSessionDTO{
		Date: "2031-03-04", StartTime: "10:10", EndTime: "10:50", Topic: "test 2", Notes: "Buổi bù",
	})
	if err != nil {
		t.Fatalf("giảng viên tạo buổi lẻ: %v", err)
	}
	if created.LivestreamSessionID != nil || created.Status != string(model.SessionScheduled) {
		t.Fatalf("buổi mới: scheduled, chưa có phòng: %+v", created)
	}

	// T-20: chưa tới khung mở phòng.
	if err := rooms.Sweep(ctx, liveRoomNow.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if reloadClassSession(t, f, created.ID).LivestreamSessionID != nil {
		t.Fatal("trước T-15 chưa được gắn phòng")
	}

	// T-10: job gắn và mở phòng, báo học viên.
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	live := reloadClassSession(t, f, created.ID).LivestreamSession
	if live == nil || live.Status != model.LivestreamStatusLive || live.ClassID != f.classID {
		t.Fatalf("buổi lẻ phải có phòng live của lớp: %+v", live)
	}
	if n := roomOpenedNotices(t, f); len(n[f.student]) != 1 {
		t.Fatalf("học viên nhận thông báo phòng đã mở: %+v", n)
	}

	// Thời khoá biểu của học viên trỏ vào đúng phòng (web dựa vào đây để hiện "Vào phòng").
	tt, err := sched.GetMyTimetableWithSessions(ctx, f.student, "STUDENT", liveRoomNow.AddDate(0, 0, -1), liveRoomNow.AddDate(0, 0, 1), dto.TimetableOrgFilter{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range tt.Entries {
		if e.SessionID != nil && *e.SessionID == created.ID {
			found = true
			if e.LivestreamSessionID == nil || *e.LivestreamSessionID != live.ID || e.LivestreamStatus == nil || *e.LivestreamStatus != "live" {
				t.Fatalf("mục lịch của học viên phải có phòng live: %+v", e)
			}
			if e.Notes == nil || *e.Notes != "Buổi bù" {
				t.Fatalf("mục lịch mang ghi chú của buổi (địa điểm/mô tả giảng viên nhập): %v", e.Notes)
			}
		}
	}
	if !found {
		t.Fatal("buổi lẻ phải có trên thời khoá biểu của học viên")
	}

	if _, err := f.svc.Join(ctx, live.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("học viên vào phòng buổi lẻ: %v", err)
	}
}
