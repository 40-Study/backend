package service

// Vòng đời tự động của buổi live lẻ (Postgres thật): mở phòng ở T-15, vào được tới trước E+15, đóng cứng ở E+15 (cả
// scheduled lẫn live), không bao giờ mở lại; LiveKit lỗi thì thử lại trong khung, vẫn đóng sau E+15; dọn phòng thử lại độc
// lập; nhiều worker không tạo hai phòng; dời lịch/huỷ/kết thúc sớm được tôn trọng; tồn đọng quá giờ được chốt; buổi gắn
// buổi học không bị job này xử lý.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/livekit/protocol/livekit"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// lifecycleLivekit: LiveKit giả đếm số lần tạo/xoá phòng theo tên phòng.
type lifecycleLivekit struct {
	*roomLivekit
	mu        sync.Mutex
	created   map[string]int
	deleted   map[string]int
	deleteErr error
}

func newLifecycleLivekit() *lifecycleLivekit {
	return &lifecycleLivekit{roomLivekit: newRoomLivekit(), created: map[string]int{}, deleted: map[string]int{}}
}

func (l *lifecycleLivekit) CreateRoom(ctx context.Context, req dto.CreateRoomDTO) (*livekit.Room, error) {
	if _, err := l.roomLivekit.CreateRoom(ctx, req); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.created[req.RoomName]++
	return &livekit.Room{Name: req.RoomName}, nil
}

func (l *lifecycleLivekit) DeleteRoom(_ context.Context, room string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.deleteErr != nil {
		return l.deleteErr
	}
	l.deleted[room]++
	return nil
}

func (l *lifecycleLivekit) counts(room string) (int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.created[room], l.deleted[room]
}

// vn: giờ Việt Nam ngày 04/03/2031 (cùng ngày với liveRoomNow).
func vn(h, m int) time.Time { return time.Date(2031, 3, 4, h, m, 0, 0, sessionDayZone) }

func newOneOffFixture(t *testing.T) (*liveRoomFixture, *lifecycleLivekit, *OneOffLivestreamLifecycleService) {
	t.Helper()
	f := newLiveRoomFixture(t)
	lk := newLifecycleLivekit()
	f.svc.livekitSvc = lk
	return f, lk, NewOneOffLivestreamLifecycleService(f.db, f.svc)
}

// oneOff tạo buổi live lẻ có lịch [start, end) (end nil = không có giờ kết thúc).
func (f *liveRoomFixture) oneOff(status model.LivestreamSessionStatus, start time.Time, end *time.Time) model.LivestreamSession {
	f.t.Helper()
	s := model.LivestreamSession{Title: "Live lẻ", HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: status, MaxViewers: 100, ScheduledAt: &start, ScheduledEndAt: end}
	mustCreate(f.t, f.db, &s)
	return s
}

func (f *liveRoomFixture) liveRow(id uuid.UUID) model.LivestreamSession {
	f.t.Helper()
	var s model.LivestreamSession
	if err := f.db.Unscoped().First(&s, "id = ?", id).Error; err != nil {
		f.t.Fatal(err)
	}
	return s
}

func sweepAt(t *testing.T, svc *OneOffLivestreamLifecycleService, now time.Time) {
	t.Helper()
	if err := svc.Sweep(context.Background(), now); err != nil {
		t.Fatalf("sweep %s: %v", now.Format("15:04:05"), err)
	}
}

// Ví dụ nghiệm thu: buổi 19:00-20:00 mở lúc 18:45, 20:14 vẫn vào được (phòng còn), 20:15 đóng và không mở lại. Worker
// mới (khởi động lại) tiếp tục đúng từ DB.
func TestOneOffLifecycle_WindowEdgesAndRestart_Postgres(t *testing.T) {
	f, lk, svc := newOneOffFixture(t)
	s := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(20, 0)))

	sweepAt(t, svc, vn(18, 44).Add(59*time.Second))
	if got := f.liveRow(s.ID); got.Status != model.LivestreamStatusScheduled {
		t.Fatalf("trước T-15: vẫn scheduled, có %s", got.Status)
	}
	if c, _ := lk.counts(s.RoomName); c != 0 {
		t.Fatalf("trước T-15 không được có phòng, đã tạo %d", c)
	}

	sweepAt(t, svc, vn(18, 45))
	if got := f.liveRow(s.ID); got.Status != model.LivestreamStatusLive {
		t.Fatalf("đúng T-15: phòng mở (live), có %s", got.Status)
	}

	restarted := NewOneOffLivestreamLifecycleService(f.db, f.svc) // worker khởi động lại: không có trạng thái trong bộ nhớ
	sweepAt(t, restarted, vn(20, 14).Add(59*time.Second))
	if got := f.liveRow(s.ID); got.Status != model.LivestreamStatusLive {
		t.Fatalf("E+14:59: phòng còn mở, có %s", got.Status)
	}
	if c, d := lk.counts(s.RoomName); c != 1 || d != 0 {
		t.Fatalf("đúng một phòng, chưa xoá: tạo %d xoá %d", c, d)
	}

	sweepAt(t, restarted, vn(20, 15))
	got := f.liveRow(s.ID)
	if got.Status != model.LivestreamStatusEnded || got.EndedAt == nil || got.RoomClosedAt == nil {
		t.Fatalf("đúng E+15: ended, có ended_at và room_closed_at: %+v", got)
	}
	if _, d := lk.counts(s.RoomName); d != 1 {
		t.Fatalf("đóng thì xoá phòng (ngắt mọi người) đúng một lần, xoá %d", d)
	}

	sweepAt(t, restarted, vn(20, 16))
	if c, _ := lk.counts(s.RoomName); c != 1 || f.liveRow(s.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("đã đóng thì không bao giờ mở lại")
	}
	// Task tự mở cũ (asynq) chạy muộn cũng không mở lại.
	if _, err := f.svc.startAsSystemAt(context.Background(), s.ID, vn(20, 17)); err != nil && !errors.Is(err, ErrLivestreamStateConflict) {
		t.Fatal(err)
	}
	if c, _ := lk.counts(s.RoomName); c != 1 {
		t.Fatal("task cũ không được tạo lại phòng")
	}
}

// Không có giờ kết thúc: E = T + 1 giờ, đóng ở T + 75 phút. Buổi scheduled chưa từng mở (LiveKit lỗi suốt khung) vẫn chốt
// ended đúng giờ; LiveKit hồi lại trong khung thì lượt sau mở.
func TestOneOffLifecycle_MissingEndAndLivekitFailures_Postgres(t *testing.T) {
	f, lk, svc := newOneOffFixture(t)
	noEnd := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), nil)
	down := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(19, 30)))

	lk.createRoomErr = errors.New("dial tcp livekit: connection refused")
	sweepAt(t, svc, vn(18, 45))
	if f.liveRow(noEnd.ID).Status != model.LivestreamStatusScheduled {
		t.Fatal("LiveKit lỗi: giữ scheduled để lượt sau thử lại")
	}
	lk.createRoomErr = nil
	sweepAt(t, svc, vn(18, 45).Add(30*time.Second))
	if f.liveRow(noEnd.ID).Status != model.LivestreamStatusLive || f.liveRow(down.ID).Status != model.LivestreamStatusLive {
		t.Fatal("LiveKit hồi lại trong khung: lượt sau mở phòng")
	}

	// Buổi thứ ba: LiveKit lỗi cả khung, và xoá phòng cũng lỗi.
	never := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(19, 30)))
	lk.createRoomErr = errors.New("dial tcp livekit: connection refused")
	lk.deleteErr = errors.New("dial tcp livekit: connection refused")
	sweepAt(t, svc, vn(19, 44).Add(59*time.Second))
	if f.liveRow(never.ID).Status != model.LivestreamStatusScheduled {
		t.Fatal("trước E+15 vẫn scheduled")
	}
	sweepAt(t, svc, vn(19, 45))
	for _, id := range []uuid.UUID{never.ID, down.ID} {
		got := f.liveRow(id)
		if got.Status != model.LivestreamStatusEnded || got.RoomClosedAt != nil {
			t.Fatalf("E+15: ended dù LiveKit lỗi, phòng chưa dọn được (room_closed_at nil): %+v", got)
		}
	}
	if f.liveRow(noEnd.ID).Status != model.LivestreamStatusLive {
		t.Fatal("không có E: chưa tới T+75 thì còn mở")
	}

	lk.createRoomErr, lk.deleteErr = nil, nil
	sweepAt(t, svc, vn(19, 46))
	if f.liveRow(down.ID).RoomClosedAt == nil {
		t.Fatal("LiveKit hồi lại: dọn phòng thử lại độc lập và xong")
	}
	if f.liveRow(never.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("đã ended không bao giờ mở lại")
	}

	sweepAt(t, svc, vn(20, 14).Add(59*time.Second))
	if f.liveRow(noEnd.ID).Status != model.LivestreamStatusLive {
		t.Fatal("T+74:59 vẫn mở")
	}
	sweepAt(t, svc, vn(20, 15))
	if f.liveRow(noEnd.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("T+75 (E mặc định + 15): đóng")
	}
}

// Nhiều worker cùng lúc ở T-15: đúng một phòng (room_name cố định), một hàng live; cùng lúc ở E+15: chốt ended một lần,
// không mở lại.
func TestOneOffLifecycle_ConcurrentWorkers_Postgres(t *testing.T) {
	f, lk, svc := newOneOffFixture(t)
	s := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(20, 0)))
	run := func(now time.Time) {
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := NewOneOffLivestreamLifecycleService(f.db, f.svc).Sweep(context.Background(), now); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
	}
	run(vn(18, 45))
	var rooms int64
	f.db.Model(&model.LivestreamSession{}).Where("class_id = ?", f.classID).Count(&rooms)
	if rooms != 1 || f.liveRow(s.ID).Status != model.LivestreamStatusLive {
		t.Fatalf("một phiên, live: có %d phiên, trạng thái %s", rooms, f.liveRow(s.ID).Status)
	}
	lk.mu.Lock()
	names := len(lk.created)
	lk.mu.Unlock()
	if names != 1 {
		t.Fatalf("chỉ một tên phòng được tạo, có %d", names)
	}
	run(vn(20, 15))
	// Chốt "ended" là UPDATE có điều kiện (một worker thắng); xoá phòng idempotent nên worker khác dọn trùng là vô hại.
	got := f.liveRow(s.ID)
	if c, d := lk.counts(s.RoomName); c < 1 || d < 1 || got.Status != model.LivestreamStatusEnded || got.RoomClosedAt == nil {
		t.Fatalf("đóng: tạo %d xoá %d, trạng thái %s, room_closed_at %v", c, d, got.Status, got.RoomClosedAt)
	}
	_ = svc
}

// Dời lịch được tôn trọng ở mỗi lượt; huỷ (xoá) không bao giờ mở; kết thúc sớm không mở lại và phòng (có thể bị token cũ
// tạo lại) bị xoá tiếp ở mỗi lượt trong khung còn lại.
func TestOneOffLifecycle_RescheduleCancelEarlyEnd_Postgres(t *testing.T) {
	f, lk, svc := newOneOffFixture(t)
	moved := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(20, 0)))
	cancelled := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(20, 0)))
	early := f.oneOff(model.LivestreamStatusScheduled, vn(19, 0), timePtr(vn(20, 0)))

	if err := f.db.Model(&model.LivestreamSession{}).Where("id = ?", moved.ID).
		Updates(map[string]interface{}{"scheduled_at": vn(21, 0), "scheduled_end_at": vn(22, 0)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Delete(&model.LivestreamSession{}, "id = ?", cancelled.ID).Error; err != nil {
		t.Fatal(err)
	}
	sweepAt(t, svc, vn(18, 45))
	if f.liveRow(moved.ID).Status != model.LivestreamStatusScheduled {
		t.Fatal("dời sang 21:00: 18:45 chưa mở")
	}
	if c, _ := lk.counts(cancelled.RoomName); c != 0 || f.liveRow(cancelled.ID).Status != model.LivestreamStatusScheduled {
		t.Fatal("buổi đã huỷ (xoá) không bao giờ mở")
	}
	if f.liveRow(early.ID).Status != model.LivestreamStatusLive {
		t.Fatal("buổi đúng giờ mở ở 18:45")
	}

	// Giảng viên kết thúc sớm.
	if err := f.db.Model(&model.LivestreamSession{}).Where("id = ?", early.ID).
		Updates(map[string]interface{}{"status": model.LivestreamStatusEnded, "ended_at": vn(19, 10)}).Error; err != nil {
		t.Fatal(err)
	}
	_, before := lk.counts(early.RoomName)
	sweepAt(t, svc, vn(19, 11))
	sweepAt(t, svc, vn(19, 12))
	if c, d := lk.counts(early.RoomName); c != 1 || d < before+2 {
		t.Fatalf("kết thúc sớm: không mở lại, xoá phòng mỗi lượt trong khung (tạo %d, xoá %d -> %d)", c, before, d)
	}
	if f.liveRow(early.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("kết thúc sớm giữ ended")
	}

	sweepAt(t, svc, vn(20, 45))
	if f.liveRow(moved.ID).Status != model.LivestreamStatusLive {
		t.Fatal("dời sang 21:00: 20:45 mở")
	}
	sweepAt(t, svc, vn(22, 15))
	if f.liveRow(moved.ID).Status != model.LivestreamStatusEnded {
		t.Fatal("dời sang 21:00-22:00: đóng ở 22:15")
	}
	// Sau mốc đóng: dọn phòng xong một lần thì dừng gọi LiveKit.
	_, d1 := lk.counts(early.RoomName)
	sweepAt(t, svc, vn(22, 16))
	sweepAt(t, svc, vn(22, 17))
	if _, d2 := lk.counts(early.RoomName); d2 > d1+1 {
		t.Fatalf("qua mốc đóng thì không xoá phòng mãi: %d -> %d", d1, d2)
	}
}

// Tồn đọng quá giờ (scheduled và live từ hôm trước) được chốt ended trong một lượt, không mở phòng nào.
func TestOneOffLifecycle_StaleOverdueBacklog_Postgres(t *testing.T) {
	f, lk, svc := newOneOffFixture(t)
	var ids []uuid.UUID
	for i := 0; i < 3; i++ {
		ids = append(ids, f.oneOff(model.LivestreamStatusScheduled, vn(8, 0).AddDate(0, 0, -1-i), nil).ID)
		ids = append(ids, f.oneOff(model.LivestreamStatusLive, vn(8, 0).AddDate(0, 0, -1-i), timePtr(vn(9, 0).AddDate(0, 0, -1-i))).ID)
	}
	sweepAt(t, svc, liveRoomNow)
	for _, id := range ids {
		if f.liveRow(id).Status != model.LivestreamStatusEnded {
			t.Fatalf("buổi quá giờ %s phải ended", id)
		}
	}
	lk.mu.Lock()
	defer lk.mu.Unlock()
	if len(lk.created) != 0 {
		t.Fatalf("tồn đọng không được mở phòng nào: %v", lk.created)
	}
}

// Phiên gắn buổi học do job buổi học quản: job buổi lẻ không mở, không đóng (job buổi học có hoãn đóng khi host còn
// trong phòng).
func TestOneOffLifecycle_SkipsClassSessionRooms_Postgres(t *testing.T) {
	f, rooms := newClassSessionLiveRoomFixture(t)
	lk := newLifecycleLivekit()
	f.svc.livekitSvc = lk
	svc := NewOneOffLivestreamLifecycleService(f.db, f.svc)
	cs := classSessionAt(f, 1, "10:10", "11:00", nil)

	lk.createRoomErr = errors.New("dial tcp livekit: connection refused")
	if err := rooms.Sweep(context.Background(), liveRoomNow); err != nil {
		t.Fatal(err)
	}
	live := reloadClassSession(t, f, cs.ID).LivestreamSession
	if live == nil || live.Status != model.LivestreamStatusScheduled {
		t.Fatalf("job buổi học đã gắn phiên, LiveKit lỗi nên còn scheduled: %+v", live)
	}
	lk.createRoomErr = nil
	sweepAt(t, svc, liveRoomNow.Add(time.Second))
	if f.liveRow(live.ID).Status != model.LivestreamStatusScheduled {
		t.Fatal("job buổi lẻ không được mở phòng của buổi học")
	}
	if err := f.db.Model(&model.LivestreamSession{}).Where("id = ?", live.ID).Update("status", model.LivestreamStatusLive).Error; err != nil {
		t.Fatal(err)
	}
	sweepAt(t, svc, vn(11, 20))
	if f.liveRow(live.ID).Status != model.LivestreamStatusLive {
		t.Fatal("job buổi lẻ không được đóng phòng của buổi học")
	}
	if _, d := lk.counts(live.RoomName); d != 0 {
		t.Fatal("job buổi lẻ không được xoá phòng của buổi học")
	}
}

// Start/Join kiểm khung phòng ở server (đồng hồ thật): trước T-15 mọi vai trò bị từ chối; trong khung vào được và token hết
// hạn đúng E+15 (token cũ không dùng được sau khi đóng); sau E+15 bị từ chối kể cả khi job chưa chạy; chủ buổi cũng thấy
// "ended" cho buổi quá mốc đóng.
func TestOneOffLifecycle_StartJoinEnforceWindow_Postgres(t *testing.T) {
	f, lk, _ := newOneOffFixture(t)
	ctx := context.Background()
	now := time.Now()

	tooEarly := f.oneOff(model.LivestreamStatusScheduled, now.Add(16*time.Minute), timePtr(now.Add(76*time.Minute)))
	if _, err := f.svc.Start(ctx, f.host, false, tooEarly.ID); !errors.Is(err, errRoomNotOpenYet) {
		t.Fatalf("host bắt đầu trước T-15: muốn errRoomNotOpenYet, có %v", err)
	}
	for _, who := range []uuid.UUID{f.host, f.student} {
		if _, err := f.svc.Join(ctx, tooEarly.ID, who, false, dto.JoinLivestreamDTO{}); !isJoinCode(err, JoinCodeSessionNotLive) {
			t.Fatalf("vào trước T-15 (%s): muốn SESSION_NOT_LIVE, có %v", who, err)
		}
	}

	inWindow := f.oneOff(model.LivestreamStatusScheduled, now.Add(14*time.Minute), timePtr(now.Add(44*time.Minute)))
	if _, err := f.svc.Join(ctx, inWindow.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("học viên vào trong khung: %v", err)
	}
	lk.mu.Lock()
	ttl := lk.tokens[len(lk.tokens)-1].ValidFor
	lk.mu.Unlock()
	want := now.Add(59 * time.Minute).Sub(time.Now())
	if ttl <= 0 || ttl > want+time.Second || ttl < want-time.Minute {
		t.Fatalf("token hết hạn đúng E+15 (~%s), có %s", want, ttl)
	}

	closedLive := f.oneOff(model.LivestreamStatusLive, now.Add(-90*time.Minute), timePtr(now.Add(-16*time.Minute)))
	if _, err := f.svc.Join(ctx, closedLive.ID, f.student, false, dto.JoinLivestreamDTO{}); !isJoinCode(err, JoinCodeSessionEnded) {
		t.Fatalf("vào sau E+15 khi job chưa chạy: muốn SESSION_ENDED, có %v", err)
	}
	closedScheduled := f.oneOff(model.LivestreamStatusScheduled, now.Add(-90*time.Minute), timePtr(now.Add(-16*time.Minute)))
	if _, err := f.svc.Start(ctx, f.host, false, closedScheduled.ID); !errors.Is(err, errRoomClosed) {
		t.Fatalf("bắt đầu sau E+15: muốn errRoomClosed, có %v", err)
	}
	detail, err := f.svc.GetByID(ctx, f.host, false, closedScheduled.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != string(model.LivestreamStatusEnded) {
		t.Fatalf("chủ buổi thấy buổi quá mốc đóng là ended, có %q", detail.Status)
	}
	stillOpen := f.oneOff(model.LivestreamStatusLive, now.Add(-70*time.Minute), timePtr(now.Add(-10*time.Minute)))
	if _, err := f.svc.Join(ctx, stillOpen.ID, f.student, false, dto.JoinLivestreamDTO{}); err != nil {
		t.Fatalf("E+10 (trong 15 phút sau giờ kết thúc) vẫn vào được: %v", err)
	}
}

func isJoinCode(err error, code string) bool {
	var known *apperr.KnownError
	return errors.As(err, &known) && known.Code == code
}

// Phiên live tạo tay không gắn buổi học, quên kết thúc từ nhiều ngày trước (QA: "[QA] Livestream test mobile" live từ 30/11,
// có scheduled_end_at): lượt quét chốt ended. Phiên mở tay không có lịch đóng sau started_at + 4 giờ; chưa từng bắt đầu thì
// không tự đóng.
func TestOneOffLifecycle_StaleManualLiveSessionsEnded_Postgres(t *testing.T) {
	f, lk, svc := newOneOffFixture(t)
	threeDaysAgo := liveRoomNow.AddDate(0, 0, -3)
	withEnd := f.oneOff(model.LivestreamStatusLive, threeDaysAgo, timePtr(threeDaysAgo.Add(2*time.Hour)))
	mk := func(startedAgo time.Duration) model.LivestreamSession {
		at := liveRoomNow.Add(-startedAgo)
		s := model.LivestreamSession{Title: "Mở tay", HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
			Status: model.LivestreamStatusLive, MaxViewers: 100, StartedAt: &at}
		mustCreate(t, f.db, &s)
		return s
	}
	oldUnscheduled := mk(72 * time.Hour)
	edge := mk(OneOffUnscheduledMaxDuration)
	recent := mk(OneOffUnscheduledMaxDuration - time.Second)
	// Chỉ có scheduled_end_at (không scheduled_at): Go không giới hạn Start/Join nên SQL cũng không đóng theo lịch, chỉ theo
	// started_at + 4 giờ.
	endOnly := mk(time.Hour)
	if err := f.db.Model(&model.LivestreamSession{}).Where("id = ?", endOnly.ID).Update("scheduled_end_at", threeDaysAgo).Error; err != nil {
		t.Fatal(err)
	}
	idle := model.LivestreamSession{Title: "Chưa bắt đầu", HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusScheduled, MaxViewers: 100}
	mustCreate(t, f.db, &idle)

	sweepAt(t, svc, liveRoomNow)
	for name, id := range map[string]uuid.UUID{"có giờ kết thúc, 3 ngày trước": withEnd.ID, "không lịch, 3 ngày trước": oldUnscheduled.ID, "không lịch, đúng 4 giờ": edge.ID} {
		got := f.liveRow(id)
		if got.Status != model.LivestreamStatusEnded || got.EndedAt == nil {
			t.Errorf("%s: phải ended, có %s", name, got.Status)
		}
	}
	if _, d := lk.counts(withEnd.RoomName); d != 1 {
		t.Errorf("đóng phiên cũ thì xoá phòng, xoá %d", d)
	}
	if f.liveRow(recent.ID).Status != model.LivestreamStatusLive {
		t.Error("không lịch, chưa tới 4 giờ: còn live")
	}
	if f.liveRow(endOnly.ID).Status != model.LivestreamStatusLive {
		t.Error("chỉ có scheduled_end_at, bắt đầu 1 giờ trước: còn live (cùng quy tắc với Start/Join)")
	}
	if f.liveRow(idle.ID).Status != model.LivestreamStatusScheduled {
		t.Error("không lịch, chưa từng bắt đầu: không tự đóng")
	}
}
