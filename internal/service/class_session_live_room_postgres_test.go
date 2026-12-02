package service

// Job phòng live của buổi học theo lịch (Postgres thật): T-15 tạo đúng MỘT phiên cho mỗi buổi dù chạy song song/lặp
// lại, host là giảng viên chính hoặc người dạy thay, mở phòng và báo "phòng đã mở" đúng một lần cho giảng viên +
// học viên; LiveKit lỗi thì giữ scheduled và lượt sau thử lại; hết giờ +15 phút đóng phòng và chốt buổi completed.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// liveRoomNow: "bây giờ" cố định của các test này, thứ Ba 04/03/2031 10:00 giờ Việt Nam.
var liveRoomNow = time.Date(2031, 3, 4, 10, 0, 0, 0, sessionDayZone)

func newClassSessionLiveRoomFixture(t *testing.T) (*liveRoomFixture, *ClassSessionLiveRoomService) {
	t.Helper()
	f := newLiveRoomFixture(t)
	if err := f.db.Model(&model.Class{}).Where("id = ?", f.classID).Update("status", "active").Error; err != nil {
		t.Fatal(err)
	}
	return f, NewClassSessionLiveRoomService(f.db, f.svc, nil)
}

// classSession tạo một buổi của lớp fixture ngày 04/03/2031, giờ "HH:MM".
func classSessionAt(f *liveRoomFixture, n int, start, end string, substitute *uuid.UUID) model.ClassSession {
	f.t.Helper()
	topic := "Hàm và phạm vi"
	cs := model.ClassSession{ClassID: f.classID, SessionNumber: n, Date: time.Date(2031, 3, 4, 0, 0, 0, 0, sessionDayZone),
		StartTime: model.TimeOfDay(start), EndTime: model.TimeOfDay(end), Status: model.SessionScheduled, Topic: &topic,
		SubstituteTeacherID: substitute}
	mustCreate(f.t, f.db, &cs)
	return cs
}

func reloadClassSession(t *testing.T, f *liveRoomFixture, id uuid.UUID) model.ClassSession {
	t.Helper()
	var cs model.ClassSession
	if err := f.db.Preload("LivestreamSession").First(&cs, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return cs
}

func roomOpenedNotices(t *testing.T, f *liveRoomFixture) map[uuid.UUID][]model.Notification {
	t.Helper()
	var all []model.Notification
	if err := f.db.Where("notification_type = ?", model.NotificationTypeLiveRoomOpened).Find(&all).Error; err != nil {
		t.Fatal(err)
	}
	out := map[uuid.UUID][]model.Notification{}
	for _, n := range all {
		out[n.UserID] = append(out[n.UserID], n)
	}
	return out
}

func TestClassSessionLiveRoomOpensOnceAtT15_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	due := classSessionAt(f, 1, "10:10", "11:10", nil)
	later := classSessionAt(f, 2, "10:20", "11:20", nil) // T-20: chưa tới khung mở
	over := classSessionAt(f, 3, "08:00", "09:00", nil)  // đã hết giờ: không mở

	// Nhiều worker cùng lúc + chạy lại: vẫn đúng một phiên, một thông báo cho mỗi người.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	var count int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&count)
	if count != 1 {
		t.Fatalf("muốn đúng 1 phiên live cho lớp, có %d", count)
	}
	got := reloadClassSession(t, f, due.ID)
	if got.LivestreamSession == nil {
		t.Fatal("buổi T-10 phải được gắn phiên live")
	}
	live := got.LivestreamSession
	if live.Status != model.LivestreamStatusLive || live.HostID != f.teacher || live.Title != "Buổi 1: Hàm và phạm vi" ||
		live.ScheduledAt == nil || !live.ScheduledAt.Equal(liveRoomNow.Add(10*time.Minute)) {
		t.Fatalf("phiên phải live, host = giảng viên chính, đúng tiêu đề và giờ: %+v", live)
	}
	for _, id := range []uuid.UUID{later.ID, over.ID} {
		if reloadClassSession(t, f, id).LivestreamSessionID != nil {
			t.Fatalf("buổi %s ngoài khung mở không được gắn phiên", id)
		}
	}

	notices := roomOpenedNotices(t, f)
	for _, who := range []uuid.UUID{f.teacher, f.student} {
		if len(notices[who]) != 1 || *notices[who][0].ReferenceType != "livestream" || *notices[who][0].ReferenceID != live.ID {
			t.Fatalf("giảng viên và học viên nhận đúng 1 thông báo trỏ vào phiên: %+v", notices[who])
		}
	}
	if len(notices) != 2 {
		t.Fatalf("chỉ giảng viên + học viên của lớp nhận thông báo, có %d người", len(notices))
	}

	// Học viên vào phòng được (phòng đã live), và lịch (của giảng viên) có phòng của buổi.
	if _, err := f.svc.Join(ctx, live.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("học viên vào phòng: %v", err)
	}
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	tt, err := sched.GetMyTimetableWithSessions(ctx, f.teacher, "TEACHER", liveRoomNow.AddDate(0, 0, -1), liveRoomNow.AddDate(0, 0, 1), dto.TimetableOrgFilter{})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, e := range tt.Entries {
		if e.SessionID == nil {
			continue
		}
		switch *e.SessionID {
		case due.ID:
			seen++
			if e.LivestreamSessionID == nil || *e.LivestreamSessionID != live.ID || e.LivestreamStatus == nil || *e.LivestreamStatus != "live" {
				t.Fatalf("mục lịch của buổi phải có livestream_session_id và livestream_status live: %+v", e)
			}
		case later.ID:
			seen++
			if e.LivestreamSessionID != nil || e.LivestreamStatus != nil {
				t.Fatalf("buổi chưa có phòng không có trường phòng: %+v", e)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("thiếu mục lịch của buổi (thấy %d)", seen)
	}
}

func TestClassSessionLiveRoomSubstituteHosts_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	sub := f.user("Cô dạy thay")
	cs := classSessionAt(f, 1, "10:05", "11:00", &sub)
	if err := rooms.Sweep(context.Background(), liveRoomNow); err != nil {
		t.Fatal(err)
	}
	live := reloadClassSession(t, f, cs.ID).LivestreamSession
	if live == nil || live.HostID != sub || live.Status != model.LivestreamStatusLive {
		t.Fatalf("host phải là người dạy thay: %+v", live)
	}
	if notices := roomOpenedNotices(t, f); len(notices[sub]) != 1 {
		t.Fatalf("người dạy thay phải nhận thông báo phòng đã mở: %+v", notices)
	}
}

func TestClassSessionLiveRoomRetriesWhenLivekitDown_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "10:15", "11:15", nil)
	f.lk.createRoomErr = errors.New("dial tcp livekit: connection refused")
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatalf("LiveKit lỗi không được làm hỏng cả lượt quét: %v", err)
	}
	live := reloadClassSession(t, f, cs.ID).LivestreamSession
	if live == nil || live.Status != model.LivestreamStatusScheduled {
		t.Fatalf("LiveKit lỗi: phiên đã gắn nhưng giữ scheduled: %+v", live)
	}
	if n := roomOpenedNotices(t, f); len(n) != 0 {
		t.Fatalf("chưa mở phòng thì chưa báo: %+v", n)
	}

	f.lk.createRoomErr = nil
	if err := rooms.Sweep(ctx, liveRoomNow.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	again := reloadClassSession(t, f, cs.ID).LivestreamSession
	if again == nil || again.ID != live.ID || again.Status != model.LivestreamStatusLive {
		t.Fatalf("lượt sau mở đúng phiên cũ: %+v", again)
	}
	if n := roomOpenedNotices(t, f); len(n[f.student]) != 1 {
		t.Fatalf("mở được thì báo: %+v", n)
	}
}

func TestClassSessionLiveRoomClosesAfterEndPlus15_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	var stopped []uuid.UUID
	f.svc.SetRecordingStopper(func(_ context.Context, id uuid.UUID) error {
		stopped = append(stopped, id)
		return ErrNoOpenRecording
	})
	attach := func(cs model.ClassSession, status model.LivestreamSessionStatus) model.LivestreamSession {
		at, _ := cs.StartTime.On(cs.Date, sessionDayZone)
		l := model.LivestreamSession{Title: "Buổi", HostID: f.teacher, ClassID: f.classID, RoomName: uuid.NewString(), Status: status, ScheduledAt: &at}
		mustCreate(t, f.db, &l)
		if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", l.ID).Error; err != nil {
			t.Fatal(err)
		}
		return l
	}
	ended := classSessionAt(f, 1, "08:30", "09:45", nil) // hết giờ + 15 = 10:00: đóng
	endedLive := attach(ended, model.LivestreamStatusLive)
	f.svc.redis.SAdd(ctx, livestreamJoinedKey(endedLive.ID), f.student.String())
	neverOpened := classSessionAt(f, 2, "07:00", "08:00", nil) // LiveKit lỗi suốt buổi: phiên còn scheduled
	neverOpenedLive := attach(neverOpened, model.LivestreamStatusScheduled)
	recent := classSessionAt(f, 3, "09:00", "09:50", nil) // hết giờ + 15 = 10:05: chưa đóng
	recentLive := attach(recent, model.LivestreamStatusLive)

	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		cs       model.ClassSession
		live     model.LivestreamSession
		liveWant model.LivestreamSessionStatus
		csWant   model.ClassSessionStatus
	}{
		{ended, endedLive, model.LivestreamStatusEnded, model.SessionCompleted},
		{neverOpened, neverOpenedLive, model.LivestreamStatusEnded, model.SessionScheduled}, // phòng chưa từng mở: không chốt buổi
		{recent, recentLive, model.LivestreamStatusLive, model.SessionScheduled},
	} {
		got := reloadClassSession(t, f, c.cs.ID)
		if got.LivestreamSession.Status != c.liveWant || got.Status != c.csWant {
			t.Fatalf("buổi %d: phòng %s (muốn %s), buổi %s (muốn %s)", c.cs.SessionNumber, got.LivestreamSession.Status, c.liveWant, got.Status, c.csWant)
		}
	}
	if n, _ := f.svc.redis.Exists(ctx, livestreamJoinedKey(endedLive.ID)).Result(); n != 0 {
		t.Fatal("đóng phòng phải dọn Redis của phiên")
	}
	if len(stopped) != 2 {
		t.Fatalf("đóng phòng phải dừng ghi hình của 2 phiên đóng, gọi %d lần", len(stopped))
	}
	// Chạy lại không đổi gì.
	if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Minute)); err != nil || len(stopped) != 2 {
		t.Fatalf("chạy lại phải an toàn: %v, stop %d", err, len(stopped))
	}
}

func TestParticipantsJoinFrom15MinutesBefore(t *testing.T) {
	at := time.Now().Add(14 * time.Minute)
	s := &model.LivestreamSession{Status: model.LivestreamStatusScheduled, ScheduledAt: &at}
	if err := checkJoinable(s, false, time.Now()); err != nil {
		t.Fatalf("T-14: học viên vào được: %v", err)
	}
	at = time.Now().Add(16 * time.Minute)
	if err := checkJoinable(s, false, time.Now()); err == nil {
		t.Fatal("T-16: học viên chưa vào được")
	}
}
