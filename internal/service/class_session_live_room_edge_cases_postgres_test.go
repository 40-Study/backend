package service

// Các ca biên của phòng live tự động (Postgres thật): ghi buổi từ struct cũ không xoá phòng đã gắn / không hoàn tác
// completed; lớp đã có phiên tạo tay trùng giờ thì gắn phiên đó; host còn trong phòng thì hoãn đóng từng 5 phút tới
// tối đa hết giờ + 60; nhắc lịch của buổi có phòng không lặp (T-15 thay bằng "phòng đã mở", phụ huynh vẫn được nhắc,
// người dạy thay vẫn được nhắc lúc vào giờ).

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestUpdateSessionFromStaleRowKeepsLiveRoomAndCompletedStatus_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	stale := reloadClassSession(t, f, cs.ID) // đọc TRƯỚC khi lượt quét gắn phòng (như handler sửa ghi chú lúc T-15)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	liveID := *reloadClassSession(t, f, cs.ID).LivestreamSessionID

	repo := repository.NewScheduleRepository(f.db)
	notes := "Mang laptop"
	stale.Notes = &notes
	if err := repo.UpdateSession(ctx, &stale, "notes"); err != nil {
		t.Fatal(err)
	}
	got := reloadClassSession(t, f, cs.ID)
	if got.LivestreamSessionID == nil || *got.LivestreamSessionID != liveID || got.Notes == nil || *got.Notes != notes {
		t.Fatalf("ghi ghi chú từ struct cũ phải giữ phòng đã gắn: phòng %v, ghi chú %v", got.LivestreamSessionID, got.Notes)
	}
	// Job vừa chốt completed; struct cũ (scheduled) ghi chủ đề không được hoàn tác trạng thái.
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("status", model.SessionCompleted).Error; err != nil {
		t.Fatal(err)
	}
	topic := "Ôn tập"
	stale.Topic = &topic
	if err := repo.UpdateSession(ctx, &stale, "topic"); err != nil {
		t.Fatal(err)
	}
	if got := reloadClassSession(t, f, cs.ID); got.Status != model.SessionCompleted || got.LivestreamSessionID == nil {
		t.Fatalf("struct cũ không được hoàn tác completed hay xoá phòng: %s, %v", got.Status, got.LivestreamSessionID)
	}
	// Lượt quét sau không tạo phòng thứ hai.
	if err := rooms.Sweep(ctx, liveRoomNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var count int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&count)
	if count != 1 {
		t.Fatalf("muốn đúng 1 phiên, có %d", count)
	}
}

func TestClassSessionLiveRoomAdoptsOverlappingManualLivestream_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	at, end := liveRoomNow.Add(5*time.Minute), liveRoomNow.Add(65*time.Minute)
	manual := model.LivestreamSession{Title: "Phiên tạo tay", HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusScheduled, ScheduledAt: &at, ScheduledEndAt: &end}
	mustCreate(t, f.db, &manual)
	cs := classSessionAt(f, 1, "10:10", "11:10", nil)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	got := reloadClassSession(t, f, cs.ID)
	if got.LivestreamSessionID == nil || *got.LivestreamSessionID != manual.ID || got.LivestreamSession.Status != model.LivestreamStatusLive {
		t.Fatalf("phải gắn và mở phiên tạo tay trùng giờ: %+v", got.LivestreamSession)
	}
	// Phiên được nhận làm phòng của buổi: host là giảng viên chính, giờ theo buổi.
	if l := got.LivestreamSession; l.HostID != f.teacher || !l.ScheduledAt.Equal(liveRoomNow.Add(10*time.Minute)) ||
		!l.ScheduledEndAt.Equal(liveRoomNow.Add(70*time.Minute)) {
		t.Fatalf("host và giờ của phiên tạo tay phải theo buổi: %+v", l)
	}
	var count int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&count)
	if count != 1 {
		t.Fatalf("không được tạo phòng thứ hai, có %d phiên", count)
	}
}

func TestClassSessionLiveRoomCloseWaitsForHost_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	cs := classSessionAt(f, 1, "08:30", "09:45", nil) // hết giờ + 15 = 10:00
	at := liveRoomNow.Add(-90 * time.Minute)
	live := model.LivestreamSession{Title: "Buổi", HostID: f.teacher, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusLive, ScheduledAt: &at}
	mustCreate(t, f.db, &live)
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", live.ID).Error; err != nil {
		t.Fatal(err)
	}
	status := func() model.LivestreamSessionStatus { return liveStatus(t, f, live.ID).Status }
	sweep := func(at time.Time) {
		t.Helper()
		if err := rooms.Sweep(ctx, at); err != nil {
			t.Fatal(err)
		}
	}

	f.lk.participants = []*livekit.ParticipantInfo{{Identity: f.student.String()}, {Identity: f.teacher.String()}}
	sweep(liveRoomNow) // 10:00, host còn: hoãn tới 10:05
	if status() != model.LivestreamStatusLive {
		t.Fatal("host còn trong phòng: chưa đóng lúc hết giờ + 15")
	}
	f.lk.participants = []*livekit.ParticipantInfo{{Identity: f.student.String()}}
	sweep(liveRoomNow.Add(3 * time.Minute)) // 10:03: còn trong hạn hoãn, không hỏi lại
	if status() != model.LivestreamStatusLive {
		t.Fatal("trong hạn hoãn 5 phút không đóng")
	}
	sweep(liveRoomNow.Add(5 * time.Minute)) // 10:05: host đã rời -> đóng
	if status() != model.LivestreamStatusEnded {
		t.Fatalf("host rời: hết hạn hoãn phải đóng, có %s", status())
	}
	if got := reloadClassSession(t, f, cs.ID); got.Status != model.SessionCompleted {
		t.Fatalf("phòng đã mở rồi đóng: buổi completed, có %s", got.Status)
	}

	// Trần: host vẫn còn lúc hết giờ + 60 thì đóng hẳn.
	cs2 := classSessionAt(f, 2, "08:00", "09:00", nil) // hết giờ + 60 = 10:00
	live2 := model.LivestreamSession{Title: "Buổi 2", HostID: f.teacher, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusLive, ScheduledAt: &at}
	mustCreate(t, f.db, &live2)
	if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs2.ID).Update("livestream_session_id", live2.ID).Error; err != nil {
		t.Fatal(err)
	}
	f.lk.participants = []*livekit.ParticipantInfo{{Identity: f.teacher.String()}}
	sweep(liveRoomNow.Add(-time.Minute)) // 09:59: host còn, chưa tới trần -> hoãn
	if liveStatus(t, f, live2.ID).Status != model.LivestreamStatusLive {
		t.Fatal("trước trần 60 phút vẫn hoãn khi host còn")
	}
	sweep(liveRoomNow) // 10:00 = trần
	if liveStatus(t, f, live2.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("tới hết giờ + 60 phải đóng hẳn dù host còn")
	}
}

func TestLessonRemindersForSessionWithRoomAreNotDuplicated_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	sub := f.user("Cô dạy thay")
	parent := f.user("Phụ huynh")
	mustCreate(t, f.db, &model.ParentStudentRelation{ParentUserID: parent, StudentUserID: f.student, Status: model.ParentStudentStatusActive})
	classSessionAt(f, 1, "10:15", "11:15", &sub)
	reminders := NewLessonReminderService(f.db, nil)
	count := func(user uuid.UUID) int64 {
		var n int64
		f.db.Model(&model.Notification{}).Where("user_id = ? AND notification_type = ?", user, "lesson_reminder").Count(&n)
		return n
	}

	// T-15: phòng mở + "phòng đã mở" cho GV/HV/người dạy thay; nhắc "sau 15 phút" chỉ còn cho phụ huynh.
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	if err := reminders.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{f.teacher, f.student, sub} {
		if n := count(u); n != 0 {
			t.Fatalf("T-15: giảng viên/học viên/người dạy thay không nhận nhắc 'sau 15 phút' (đã có phòng đã mở), có %d", n)
		}
	}
	if n := count(parent); n != 1 {
		t.Fatalf("T-15: phụ huynh vẫn được nhắc, có %d", n)
	}
	if opened := roomOpenedNotices(t, f); len(opened[sub]) != 1 || len(opened[parent]) != 0 {
		t.Fatalf("phòng đã mở: người dạy thay nhận, phụ huynh không: %+v", opened)
	}

	// T-0: mỗi người đúng MỘT nhắc vào giờ (qua buổi, không lặp qua phiên đã gắn), kể cả người dạy thay.
	for i := 0; i < 2; i++ {
		if err := reminders.Sweep(ctx, liveRoomNow.Add(15*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []uuid.UUID{f.teacher, f.student, sub} {
		if n := count(u); n != 1 {
			t.Fatalf("T-0: muốn đúng 1 nhắc vào giờ cho %s, có %d", u, n)
		}
	}
}
