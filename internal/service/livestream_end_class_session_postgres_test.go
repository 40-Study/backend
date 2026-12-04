package service

// Giảng viên kết thúc phòng của buổi học bằng tay (LivestreamService.End): buổi học được chốt completed với giờ kết thúc cắt về lúc
// thực sự kết thúc, bản ghi dừng, kết thúc lần hai vẫn là 409, và "Dạy ngay" sau đó tạo buổi MỚI.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestLivestreamEnd_CompletesTheClassSessionTrimsItAndStopsRecording_Postgres(t *testing.T) {
	f, svc := newStartNowFixture(t, liveRoomNow)
	ctx := context.Background()
	var stopped []uuid.UUID
	f.svc.SetRecordingStopper(func(_ context.Context, id uuid.UUID) error {
		stopped = append(stopped, id)
		return nil
	})
	started, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{}) // 10:00-11:00
	if err != nil {
		t.Fatal(err)
	}
	endAt := liveRoomNow.Add(20*time.Minute + 40*time.Second) // 10:20:40
	svc.rooms.now = func() time.Time { return endAt }

	ended, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID)
	if err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("giảng viên kết thúc phòng: %+v, %v", ended, err)
	}
	if cs := reloadClassSession(t, f, started.SessionID); cs.Status != model.SessionCompleted || cs.StartTime != "10:00" || cs.EndTime != "10:20" {
		t.Fatalf("buổi phải completed và cắt giờ kết thúc về 10:20: %s %s-%s", cs.Status, cs.StartTime, cs.EndTime)
	}
	if len(stopped) != 1 || stopped[0] != started.LivestreamID {
		t.Fatalf("phải dừng bản ghi của phòng đúng một lần: %v", stopped)
	}

	// Kết thúc lần hai: 409 như cũ, không dừng bản ghi hay đổi buổi thêm.
	if _, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID); !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatalf("kết thúc lần hai phải là ErrLivestreamStateConflict: %v", err)
	}
	if cs := reloadClassSession(t, f, started.SessionID); len(stopped) != 1 || cs.Status != model.SessionCompleted || cs.EndTime != "10:20" {
		t.Fatalf("lần hai không đổi gì: %v %s %s", stopped, cs.Status, cs.EndTime)
	}

	// "Dạy ngay" lại: buổi đã xong không còn chiếm giờ, nên tạo buổi MỚI từ bây giờ với phòng mới, không báo trùng giờ.
	later := liveRoomNow.Add(21*time.Minute + 5*time.Second) // 10:21:05
	svc.now = func() time.Time { return later }
	again, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatalf("Dạy ngay sau khi kết thúc buổi: %v", err)
	}
	if again.SessionID == started.SessionID || again.LivestreamID == started.LivestreamID || again.AlreadyRunning ||
		again.StartTime != "10:21" || again.EndTime != "11:21" || f.sessionCount() != 2 {
		t.Fatalf("phải là buổi và phòng mới: %+v (%d buổi)", again, f.sessionCount())
	}
	if cs := reloadClassSession(t, f, started.SessionID); cs.Status != model.SessionCompleted || cs.EndTime != "10:20" {
		t.Fatalf("buổi cũ giữ nguyên completed 10:00-10:20: %s %s-%s", cs.Status, cs.StartTime, cs.EndTime)
	}
}

// Kết thúc ngoài khoảng [bắt đầu, kết thúc dự kiến) thì chỉ chốt completed, giữ giờ dự kiến (host vào sớm bấm kết thúc trước giờ bắt
// đầu); job đóng phòng ở giờ kết thúc tự nhiên không bao giờ cắt giờ.
func TestLivestreamEnd_KeepsPlannedTimesOutsideTheSessionWindow_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	ctx := context.Background()
	attach := func(cs model.ClassSession) model.LivestreamSession {
		at, _ := cs.StartTime.On(cs.Date, sessionDayZone)
		l := model.LivestreamSession{Title: "Buổi", HostID: f.teacher, ClassID: f.classID, RoomName: uuid.NewString(), Status: model.LivestreamStatusLive, ScheduledAt: &at}
		mustCreate(t, f.db, &l)
		if err := f.db.Model(&model.ClassSession{}).Where("id = ?", cs.ID).Update("livestream_session_id", l.ID).Error; err != nil {
			t.Fatal(err)
		}
		return l
	}
	f.svc.SetClassSessionRooms(rooms)
	early := classSessionAt(f, 1, "10:30", "11:30", nil) // host kết thúc lúc 10:00, trước giờ bắt đầu
	earlyLive := attach(early)
	rooms.now = func() time.Time { return liveRoomNow }
	if _, err := f.svc.End(ctx, f.teacher, false, earlyLive.ID); err != nil {
		t.Fatal(err)
	}
	if cs := reloadClassSession(t, f, early.ID); cs.Status != model.SessionCompleted || cs.StartTime != "10:30" || cs.EndTime != "11:30" {
		t.Fatalf("kết thúc trước giờ bắt đầu: giữ 10:30-11:30, nhận %s %s-%s", cs.Status, cs.StartTime, cs.EndTime)
	}

	natural := classSessionAt(f, 2, "08:00", "09:00", nil) // job đóng lúc 10:00 = hết giờ + 60 phút (quá hạn)
	naturalLive := attach(natural)
	if err := rooms.Sweep(ctx, liveRoomNow); err != nil {
		t.Fatal(err)
	}
	cs := reloadClassSession(t, f, natural.ID)
	if cs.LivestreamSession.ID != naturalLive.ID || cs.Status != model.SessionCompleted || cs.EndTime != "09:00" {
		t.Fatalf("job đóng phòng chốt completed và không cắt giờ: %s %s-%s", cs.Status, cs.StartTime, cs.EndTime)
	}
}

// Phòng tạo tay không gắn buổi học: kết thúc tay chỉ đóng phòng, không có buổi nào để chốt.
func TestLivestreamEnd_RoomWithoutClassSessionJustEnds_Postgres(t *testing.T) {
	f, _ := newStartNowFixture(t, liveRoomNow)
	live := f.session(model.LivestreamStatusLive, 0, 0, false)
	ended, err := f.svc.End(context.Background(), f.teacher, false, live.ID)
	if err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("kết thúc phòng lẻ: %+v, %v", ended, err)
	}
}

// "Dạy ngay" mà phòng chưa mở được (phiên còn scheduled, đã tới khung giờ vào phòng): GV vẫn kết thúc được, DB chốt ended và
// cả phòng nhận gói session_ended; kết thúc lần hai là 409 ERR_LIVE_ALREADY_ENDED.
func TestLivestreamEnd_ScheduledSessionInJoinWindowEnds_Postgres(t *testing.T) {
	f, _ := newStartNowFixture(t, liveRoomNow)
	scheduled := f.session(model.LivestreamStatusScheduled, 0, 0, false)
	ended, err := f.svc.End(context.Background(), f.teacher, false, scheduled.ID)
	if err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("kết thúc phiên scheduled đã tới giờ: %+v, %v", ended, err)
	}
	if p := f.lk.nextPacket(t); p.Topic != LiveTopicSessionEnded {
		t.Fatalf("phải phát session_ended, nhận %s", p.Topic)
	}
	if _, err := f.svc.End(context.Background(), f.teacher, false, scheduled.ID); LivestreamConflictCode(err) != LiveCodeAlreadyEnded {
		t.Fatalf("kết thúc lần hai: muốn ERR_LIVE_ALREADY_ENDED, nhận %v", err)
	}

	early := f.session(model.LivestreamStatusScheduled, time.Hour, 0, false)
	if _, err := f.svc.End(context.Background(), f.teacher, false, early.ID); LivestreamConflictCode(err) != LiveCodeNotStarted {
		t.Fatalf("chưa tới giờ: muốn ERR_LIVE_NOT_STARTED, nhận %v", err)
	}
	if got := f.liveRow(early.ID); got.Status != model.LivestreamStatusScheduled {
		t.Fatalf("phiên chưa tới giờ phải giữ scheduled: %s", got.Status)
	}
}
