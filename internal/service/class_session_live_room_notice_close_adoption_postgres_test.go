package service

// Phòng live tự động, các ca biên thêm (Postgres thật): thông báo "phòng đã mở" bị xoá không bị gửi lại; ghi buổi
// không cột là lỗi; buổi chốt completed giữ phòng đã đóng; LiveKit lỗi thì vẫn nhắc "sau 15 phút"; không nhận phiên của
// lớp khác hay phiên đã gắn buổi khác; Redis hỏng hoặc LiveKit không trả lời danh sách người trong phòng.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestRoomOpenedNoticeNotResentAfterUserDeletesIt_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if n := roomOpenedNotices(t, f); len(n[f.student]) != 1 {
		t.Fatalf("học viên nhận 1 thông báo: %+v", n)
	}
	if err := f.db.Where("user_id = ? AND notification_type = ?", f.student, model.NotificationTypeLiveRoomOpened).
		Delete(&model.Notification{}).Error; err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Duration(i)*30*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if n := roomOpenedNotices(t, f); len(n[f.student]) != 0 || len(n[f.teacher]) != 1 {
		t.Fatalf("thông báo đã xoá không được gửi lại, người khác giữ nguyên: %+v", n)
	}
}

func TestUpdateSessionWithoutColumnsIsAnError_Postgres(t *testing.T) {
	f, _ := newClassSessionLiveRoomFixture(t)
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := repository.NewScheduleRepository(f.db).UpdateSession(context.Background(), &cs); err == nil {
		t.Fatal("UpdateSession không cột phải trả lỗi, không lặng lẽ bỏ qua")
	}
}

func TestCompletedSessionKeepsEndedRoom_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	liveID := *reloadClassSession(t, f, cs.ID).LivestreamSessionID
	// Host kết thúc sớm rồi giảng viên chốt buổi completed (trước giờ kết thúc theo lịch).
	if err := f.svc.EndAsSystem(ctx, liveID); err != nil {
		t.Fatal(err)
	}
	completed := reloadClassSession(t, f, cs.ID)
	completed.Status = model.SessionCompleted
	if err := repository.NewScheduleRepository(f.db).UpdateSession(ctx, &completed, "status"); err != nil {
		t.Fatal(err)
	}
	if err := rooms.SyncSession(ctx, &completed, liveRoomNow.Add(20*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.LivestreamSessionID == nil || *got.LivestreamSessionID != liveID {
		t.Fatalf("buổi completed phải giữ phòng đã đóng: %v", got.LivestreamSessionID)
	}
	// Sửa trạng thái khác (không mở lại sau huỷ, không dời giờ) cũng không bỏ gắn, không sinh phòng thứ hai.
	completed.Status = model.SessionInProgress
	if err := repository.NewScheduleRepository(f.db).UpdateSession(ctx, &completed, "status"); err != nil {
		t.Fatal(err)
	}
	if err := rooms.SyncSession(ctx, &completed, liveRoomNow.Add(21*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if err := rooms.Sweep(ctx, liveRoomNow.Add(22*time.Minute)); err != nil {
		t.Fatal(err)
	}
	var count int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&count)
	if got := reloadClassSession(t, f, cs.ID); count != 1 || got.LivestreamSessionID == nil || *got.LivestreamSessionID != liveID {
		t.Fatalf("không bỏ gắn, không tạo phòng thứ hai: %d phiên, gắn %v", count, got.LivestreamSessionID)
	}
}

func TestT15ReminderKeptWhenRoomCouldNotOpen_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	classSessionAt(f, 1, "10:15", "11:15", nil)
	f.lk.createRoomErr = errors.New("livekit unreachable")
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if err := NewLessonReminderService(f.db, nil).Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{f.teacher, f.student} {
		var n int64
		f.db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = ?", u, "lesson_reminder").Count(&n)
		if n != 1 {
			t.Fatalf("phòng chưa mở được: vẫn nhắc 'sau 15 phút', có %d", n)
		}
	}
}

func TestAdoptionIgnoresOtherClassAndAttachedLivestreams_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	at, end := liveRoomNow.Add(10*time.Minute), liveRoomNow.Add(70*time.Minute)
	other := model.Class{Name: "Lớp khác", Status: "active"}
	mustCreate(t, f.db, &other)
	otherLive := model.LivestreamSession{Title: "Lớp khác", HostID: f.host, ClassID: other.ID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusScheduled, ScheduledAt: &at, ScheduledEndAt: &end}
	mustCreate(t, f.db, &otherLive)
	taken := model.LivestreamSession{Title: "Đã gắn buổi khác", HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusScheduled, ScheduledAt: &at, ScheduledEndAt: &end}
	mustCreate(t, f.db, &taken)
	holder := classSessionAt(f, 9, "06:00", "07:00", nil) // buổi đã qua, đang giữ phiên "taken"
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", holder.ID).Update("livestream_session_id", taken.ID).Error; err != nil {
		t.Fatal(err)
	}
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	got := reloadClassSession(t, f, cs.ID)
	if got.LivestreamSessionID == nil || *got.LivestreamSessionID == otherLive.ID || *got.LivestreamSessionID == taken.ID {
		t.Fatalf("không được nhận phiên của lớp khác hay phiên đã gắn buổi khác: %v", got.LivestreamSessionID)
	}
}

func TestCloseDeferralWithRedisDownOrLivekitFailing_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	at := liveRoomNow.Add(-90 * time.Minute)
	attachLive := func(n int) model.LivestreamSession {
		cs := classSessionAt(f, n, "08:30", "09:45", nil) // hết giờ + 15 = 10:00
		l := model.LivestreamSession{Title: "Buổi", HostID: f.teacher, ClassID: f.classID, RoomName: uuid.NewString(),
			Status: model.LivestreamStatusLive, ScheduledAt: &at}
		mustCreate(t, f.db, &l)
		if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", l.ID).Error; err != nil {
			t.Fatal(err)
		}
		return l
	}

	// Redis hỏng: không ghi được hạn hoãn, mỗi lượt hỏi lại LiveKit; host còn thì vẫn hoãn, host rời thì đóng.
	live := attachLive(1)
	redisClient := f.svc.redis
	f.svc.redis = nil
	f.lk.participants = []*livekit.ParticipantInfo{{Identity: f.teacher.String()}}
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if liveStatus(t, f, live.ID).Status != model.LivestreamStatusLive {
		t.Fatal("Redis hỏng, host còn: vẫn hoãn đóng")
	}
	f.lk.participants = nil
	if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if liveStatus(t, f, live.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("Redis hỏng, host rời: đóng ở lượt kế")
	}
	f.svc.redis = redisClient

	// LiveKit không trả lời danh sách người trong phòng: đóng theo giờ, không treo phòng.
	live2 := attachLive(2)
	f.lk.participants = []*livekit.ParticipantInfo{{Identity: f.teacher.String()}}
	f.lk.listErr = errors.New("livekit timeout")
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if liveStatus(t, f, live2.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("ListParticipants lỗi: đóng theo giờ")
	}
}
