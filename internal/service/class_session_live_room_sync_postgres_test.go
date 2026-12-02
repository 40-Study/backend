package service

// Phòng live đã gắn đi theo buổi khi buổi bị dời hoặc huỷ (Postgres thật): dời trong khung mở thì phòng dời giờ, dời
// ra ngoài khung thì phòng cũ bị đóng + bỏ gắn và lượt quét tạo phòng mới đúng T-15 của giờ mới; huỷ buổi thì phòng
// đóng (ended), không ai nhận thêm thông báo; mở lại buổi thì phòng mới được tạo lại.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func moveClassSession(t *testing.T, f *liveRoomFixture, cs *model.ClassSession, date time.Time, start, end string) {
	t.Helper()
	cs.Date, cs.StartTime, cs.EndTime = date, model.TimeOfDay(start), model.TimeOfDay(end)
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).
		Updates(map[string]interface{}{"date": date, "start_time": start, "end_time": end}).Error; err != nil {
		t.Fatal(err)
	}
}

func liveStatus(t *testing.T, f *liveRoomFixture, id interface{}) model.LivestreamSession {
	t.Helper()
	var l model.LivestreamSession
	if err := f.db.First(&l, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return l
}

func TestClassSessionLiveRoomFollowsReschedule_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	day := time.Date(2031, 3, 4, 0, 0, 0, 0, sessionDayZone)
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	first := *reloadClassSession(t, f, cs.ID).LivestreamSessionID
	cs = reloadClassSession(t, f, cs.ID)

	// Dời sớm 5 phút, vẫn trong khung mở: cùng phòng, giờ mới.
	moveClassSession(t, f, &cs, day, "10:05", "11:00")
	if err := rooms.SyncSession(ctx, &cs, liveRoomNow, false); err != nil {
		t.Fatal(err)
	}
	got := reloadClassSession(t, f, cs.ID)
	l := liveStatus(t, f, first)
	if got.LivestreamSessionID == nil || *got.LivestreamSessionID != first || l.Status != model.LivestreamStatusLive ||
		!l.ScheduledAt.Equal(liveRoomNow.Add(5*time.Minute)) || !l.ScheduledEndAt.Equal(liveRoomNow.Add(time.Hour)) {
		t.Fatalf("dời trong khung: giữ phòng, dời giờ phòng: buổi %+v, phòng %+v", got.LivestreamSessionID, l)
	}

	// Dời sang 13:00 (ngoài khung): phòng cũ huỷ + bỏ gắn; lượt quét lúc 12:46 tạo phòng mới cho giờ mới.
	moveClassSession(t, f, &cs, day, "13:00", "14:00")
	if err := rooms.SyncSession(ctx, &cs, liveRoomNow, false); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID != nil {
		t.Fatalf("dời ra ngoài khung phải bỏ gắn phòng cũ: %v", got.LivestreamSessionID)
	}
	if l := liveStatus(t, f, first); l.Status != model.LivestreamStatusEnded {
		t.Fatalf("phòng cũ phải bị đóng, có %s", l.Status)
	}
	if err := rooms.Sweep(ctx, liveRoomNow.Add(2*time.Hour+30*time.Minute)); err != nil { // 12:30: chưa tới T-15
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID != nil {
		t.Fatal("12:30 chưa tới T-15 của 13:00, chưa được tạo phòng")
	}
	if err := rooms.Sweep(ctx, liveRoomNow.Add(2*time.Hour+46*time.Minute)); err != nil {
		t.Fatal(err)
	}
	again := reloadClassSession(t, f, cs.ID).LivestreamSession
	if again == nil || again.ID == first || again.Status != model.LivestreamStatusLive || !again.ScheduledAt.Equal(liveRoomNow.Add(3*time.Hour)) {
		t.Fatalf("lượt quét phải tạo phòng mới đúng giờ mới: %+v", again)
	}
}

func TestClassSessionLiveRoomCancelledWithSession_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	liveID := *reloadClassSession(t, f, cs.ID).LivestreamSessionID
	var before int64
	f.db.Model(&model.Notification{}).Count(&before)

	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	sched.SetLiveRoomSync(rooms.SyncSession)
	if err := sched.CancelSession(ctx, cs.ID, f.teacher, false, "Giảng viên ốm"); err != nil {
		t.Fatal(err)
	}
	if l := liveStatus(t, f, liveID); l.Status != model.LivestreamStatusEnded {
		t.Fatalf("huỷ buổi phải đóng phòng, có %s", l.Status)
	}
	var after int64
	f.db.Model(&model.Notification{}).Count(&after)
	if after != before {
		t.Fatalf("huỷ phòng không được gửi thêm thông báo nào: %d -> %d", before, after)
	}
	// Lượt quét sau không mở lại phòng đã huỷ, cũng không tạo phòng mới cho buổi đã huỷ.
	if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID == nil || *got.LivestreamSessionID != liveID ||
		liveStatus(t, f, liveID).Status != model.LivestreamStatusEnded {
		t.Fatalf("buổi huỷ giữ phòng đã huỷ, không mở lại: %+v", got.LivestreamSessionID)
	}

	// Mở lại buổi qua PUT: bỏ gắn phòng đã huỷ để lượt quét tạo phòng mới.
	status := string(model.SessionScheduled)
	if _, err := sched.UpdateSession(ctx, cs.ID, f.teacher, false, dto.UpdateClassSessionDTO{Status: &status}); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID != nil {
		t.Fatalf("mở lại buổi phải bỏ gắn phòng đã đóng: %v", got.LivestreamSessionID)
	}
	if err := rooms.Sweep(ctx, liveRoomNow.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l := reloadClassSession(t, f, cs.ID).LivestreamSession; l == nil || l.ID == liveID || l.Status != model.LivestreamStatusLive {
		t.Fatalf("buổi mở lại phải có phòng mới: %+v", l)
	}
}

func TestClassSessionLiveRoomRescheduleThroughUpdateSession_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	liveID := *reloadClassSession(t, f, cs.ID).LivestreamSessionID
	sched := NewScheduleService(repository.NewScheduleRepository(f.db), repository.NewClassRepository(f.db), repository.NewCourseRepository(f.db), nil, nil)
	sched.SetLiveRoomSync(rooms.SyncSession)
	// Dời sang hôm sau qua PUT (đồng hồ thật, buổi năm 2031 nên giờ mới ở xa ngoài khung mở): phòng cũ huỷ, bỏ gắn.
	next := "2031-03-05"
	if _, err := sched.UpdateSession(ctx, cs.ID, f.teacher, false, dto.UpdateClassSessionDTO{Date: &next}); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID != nil {
		t.Fatalf("dời buổi qua PUT phải bỏ gắn phòng cũ: %v", got.LivestreamSessionID)
	}
	if l := liveStatus(t, f, liveID); l.Status != model.LivestreamStatusEnded {
		t.Fatalf("phòng cũ phải bị đóng, có %s", l.Status)
	}
}
