package service

// fix/learning-sessions-hardening: dọn sự kiện thô cũ + thông báo điểm danh hàng loạt chạy nền — Postgres THẬT.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

func waitAttendanceNotices() { attendanceNoticeWG.Wait() }

func TestLearningRetention_DeletesOnlyOldEventsOfSettledSessions(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	_, l1, _ := w.courseLessons(w.teacher, "published", false, true)
	old := time.Now().AddDate(0, 0, -100)
	score, label := 80, model.LearningLabelEffective
	mk := func(ended, pending bool) model.LearningSession {
		s := model.LearningSession{UserID: w.child.ID, LessonID: l1.ID, ClientStartedAt: old, CreatedAt: old}
		if ended {
			end := old.Add(time.Hour)
			s.EndedAt, s.FocusScore, s.Label, s.ActiveSeconds = &end, &score, &label, 1800
		}
		w.must(w.db.Create(&s).Error)
		if pending {
			w.must(w.db.Model(&s).Update("recompute_pending", true).Error)
		}
		return s
	}
	settled, open, pending := mk(true, false), mk(false, false), mk(true, true)
	addEvent := func(s model.LearningSession, createdAt time.Time) {
		e := model.LearningSessionEvent{SessionID: s.ID, EventType: model.LearningEventPlay, AtMs: 1, CreatedAt: createdAt}
		w.must(w.db.Create(&e).Error)
	}
	addEvent(settled, old)
	addEvent(settled, old)
	addEvent(settled, time.Now().AddDate(0, 0, -10)) // trong hạn giữ
	addEvent(open, old)
	addEvent(pending, old)

	deleted, err := w.ls.PurgeOldEvents(ctx, 90)
	if err != nil || deleted != 2 {
		t.Fatalf("muốn xoá đúng 2 sự kiện cũ của phiên đã chốt, xoá %d (%v)", deleted, err)
	}
	count := func(s model.LearningSession) (n int64) {
		w.must(w.db.Model(&model.LearningSessionEvent{}).Where("session_id = ?", s.ID).Count(&n).Error)
		return n
	}
	if count(settled) != 1 || count(open) != 1 || count(pending) != 1 {
		t.Fatalf("còn lại settled=%d open=%d pending=%d, muốn 1/1/1", count(settled), count(open), count(pending))
	}
	var kept model.LearningSession
	w.must(w.db.First(&kept, "id = ?", settled.ID).Error)
	if kept.FocusScore == nil || *kept.FocusScore != 80 || kept.ActiveSeconds != 1800 {
		t.Fatalf("phiên đã tổng hợp phải giữ nguyên: %+v", kept)
	}
	// retentionDays <= 0 dùng mặc định 90: không còn gì để xoá.
	if n, err := w.ls.PurgeOldEvents(ctx, 0); err != nil || n != 0 {
		t.Fatalf("lần 2: %d %v", n, err)
	}
}

// slowNotice chặn mỗi lần gửi cho tới khi test mở `release` — chứng minh BulkMarkAttendance không chờ thông báo.
type slowNotice struct {
	release chan struct{}
	got     chan uuid.UUID
}

func (n *slowNotice) NotifyAttendance(_ context.Context, childID, _ uuid.UUID, status model.AttendanceStatus, _ int) {
	<-n.release
	if status == model.AttendanceAbsent || status == model.AttendanceLate {
		n.got <- childID
	}
}

func TestBulkMarkAttendance_ParentNoticesRunInBackground(t *testing.T) {
	w := newLearningWorld(t)
	ctx := context.Background()
	db := w.db
	c := w.class("Lớp điểm danh nền", "active", nil)
	w.must(db.Create(&model.StudentClass{StudentID: w.other.ID, ClassID: c.ID, Status: "active"}).Error)
	yesterday := time.Now().In(sessionDayZone).AddDate(0, 0, -1)
	day := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 0, 0, 0, 0, sessionDayZone)
	newSchedule := func(n attendanceNoticeSender) *ScheduleService {
		return NewScheduleService(repository.NewScheduleRepository(db), repository.NewClassRepository(db), repository.NewCourseRepository(db), nil, nil).
			WithParentNotifier(n)
	}
	bulk := func(s *ScheduleService, sess model.ClassSession) {
		t.Helper()
		_, err := s.BulkMarkAttendance(ctx, sess.ID, dto.BulkMarkAttendanceDTO{Attendances: []dto.MarkAttendanceDTO{
			{StudentID: w.child.ID.String(), Status: "absent"}, {StudentID: w.other.ID.String(), Status: "present"},
		}}, w.teacher.ID, false)
		if err != nil {
			t.Fatal(err)
		}
	}

	// 1) Request trả về trong khi notifier còn bị chặn; mở chặn thì thông báo cho con vắng mới tới.
	slow := &slowNotice{release: make(chan struct{}), got: make(chan uuid.UUID, 2)}
	done := make(chan struct{})
	go func() { bulk(newSchedule(slow), w.session(c, 1, day, "")); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("BulkMarkAttendance phải trả về mà không chờ gửi thông báo")
	}
	close(slow.release)
	select {
	case id := <-slow.got:
		if id != w.child.ID {
			t.Fatalf("thông báo cho %s, muốn con vắng %s", id, w.child.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("thông báo nền không tới")
	}
	waitAttendanceNotices()

	// 2) Notifier thật: phụ huynh nhận child_absent sau khi đợt nền xong; học sinh có mặt không sinh thông báo.
	w.link(true, true)
	notifier := NewParentActivityNotifier(repository.NewParentStudentRepository(db), repository.NewUserRepository(db),
		NewNotificationService(repository.NewNotificationRepository(db), socket.NewNotifier(socket.NewHub())))
	bulk(newSchedule(notifier), w.session(c, 2, day.AddDate(0, 0, -1), ""))
	waitAttendanceNotices()
	if got := w.noticesOf(w.parent.ID); len(got) != 1 || got[0].NotificationType != model.NotificationTypeChildAbsent {
		t.Fatalf("muốn đúng 1 child_absent, nhận %+v", got)
	}
}
