package service

// Kết thúc buổi học (Postgres thật, LiveKit giả): lỗi xoá phòng không bị nuốt, buổi chưa mở được vẫn kết thúc được trong khung giờ,
// 409 có mã phân biệt đã kết thúc / chưa bắt đầu, học sinh được báo (data channel + socket) để rời phòng và làm mới lịch.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/socket"
)

// endRoomLivekit: LiveKit giả cho kết thúc buổi, ghi lại lệnh xoá phòng và gói data đã phát.
type endRoomLivekit struct {
	*roomLivekit
	mu        sync.Mutex
	deleteErr error
	deleted   []string
	packets   []dto.SendDataDTO
}

func (l *endRoomLivekit) DeleteRoom(_ context.Context, room string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.deleted = append(l.deleted, room)
	return l.deleteErr
}

func (l *endRoomLivekit) SendData(_ context.Context, _ string, req dto.SendDataDTO) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.packets = append(l.packets, req)
	return nil
}

func newEndFixture(t *testing.T) (*liveRoomFixture, *ClassStartNowService, *endRoomLivekit) {
	t.Helper()
	f, svc := newStartNowFixture(t, liveRoomNow)
	lk := &endRoomLivekit{roomLivekit: f.lk}
	f.svc.livekitSvc = lk
	return f, svc, lk
}

func reloadLive(t *testing.T, f *liveRoomFixture, id uuid.UUID) model.LivestreamSession {
	t.Helper()
	var s model.LivestreamSession
	if err := f.db.First(&s, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return s
}

// DeleteRoom hỏng với phiên đang live: lỗi trả về kèm loại LiveKit (503/502 + reason), DB không đổi để giáo viên thử lại, và khi
// LiveKit hoạt động lại thì kết thúc được.
func TestLivestreamEnd_DeleteRoomFailureIsSurfacedAndRetryable_Postgres(t *testing.T) {
	f, svc, lk := newEndFixture(t)
	ctx := context.Background()
	started, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	lk.deleteErr = &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	if _, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID); !errors.Is(err, ErrLivekitUnavailable) {
		t.Fatalf("DeleteRoom hỏng: err = %v, muốn ErrLivekitUnavailable", err)
	}
	if got := reloadLive(t, f, started.LivestreamID); got.Status != model.LivestreamStatusLive {
		t.Fatalf("không xoá được phòng thì phiên phải còn live, nhận %s", got.Status)
	}
	if cs := reloadClassSession(t, f, started.SessionID); cs.Status == model.SessionCompleted {
		t.Fatal("buổi học không được chốt completed khi phòng chưa đóng")
	}

	lk.deleteErr = nil
	if ended, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID); err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("thử lại khi LiveKit ổn: %+v, %v", ended, err)
	}
}

// Phòng đã không còn trên LiveKit (not_found) là kết quả mong muốn, không phải lỗi.
func TestLivestreamEnd_RoomAlreadyGoneIsNotAnError_Postgres(t *testing.T) {
	f, svc, lk := newEndFixture(t)
	started, err := svc.StartNow(context.Background(), f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	lk.deleteErr = errors.New("twirp error not_found: requested room does not exist")
	if ended, err := f.svc.End(context.Background(), f.teacher, false, started.LivestreamID); err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("phòng không còn: %+v, %v", ended, err)
	}
}

// "Dạy ngay" mà phòng chưa mở được (phiên còn scheduled): giáo viên kết thúc được trong khung giờ, kể cả khi LiveKit đang hỏng.
func TestLivestreamEnd_ScheduledSessionInsideWindowCanBeEnded_Postgres(t *testing.T) {
	f, svc, lk := newEndFixture(t)
	ctx := context.Background()
	f.lk.createRoomErr = &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	if _, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{}); err == nil {
		t.Fatal("LiveKit hỏng: Dạy ngay phải báo lỗi")
	}
	var live model.LivestreamSession
	if err := f.db.Where("class_id = ?", f.classID).First(&live).Error; err != nil || live.Status != model.LivestreamStatusScheduled {
		t.Fatalf("phiên phải còn scheduled: %+v, %v", live, err)
	}
	lk.deleteErr = f.lk.createRoomErr // xoá phòng cũng không tới được LiveKit
	ended, err := f.svc.End(ctx, f.teacher, false, live.ID)
	if err != nil || ended.Status != model.LivestreamStatusEnded {
		t.Fatalf("kết thúc phiên chưa live trong khung giờ: %+v, %v", ended, err)
	}
}

// 409 có mã: đã kết thúc (web coi là xong) khác chưa bắt đầu (web phải báo lỗi); cả hai vẫn là ErrLivestreamStateConflict.
func TestLivestreamEnd_ConflictCodesDistinguishEndedFromNotStarted_Postgres(t *testing.T) {
	f, svc, _ := newEndFixture(t)
	ctx := context.Background()
	started, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID); err != nil {
		t.Fatal(err)
	}
	codeOf := func(err error) string {
		t.Helper()
		var known *apperr.KnownError
		if !errors.Is(err, ErrLivestreamStateConflict) || !errors.As(err, &known) || known.Status != 409 {
			t.Fatalf("muốn 409 ErrLivestreamStateConflict có mã, nhận %v", err)
		}
		return known.Code
	}
	_, err = f.svc.End(ctx, f.teacher, false, started.LivestreamID)
	if got := codeOf(err); got != JoinCodeSessionEnded {
		t.Errorf("đã kết thúc: mã %q, muốn %q", got, JoinCodeSessionEnded)
	}

	future := time.Now().Add(48 * time.Hour)
	notYet := model.LivestreamSession{Title: "Ngày mai", HostID: f.host, ClassID: f.classID, RoomName: uuid.NewString(),
		Status: model.LivestreamStatusScheduled, MaxViewers: 10, ScheduledAt: &future}
	mustCreate(t, f.db, &notYet)
	_, err = f.svc.End(ctx, f.host, false, notYet.ID)
	if got := codeOf(err); got != JoinCodeSessionNotLive {
		t.Errorf("chưa tới giờ: mã %q, muốn %q", got, JoinCodeSessionNotLive)
	}
}

// Kết thúc phát gói session_ended vào phòng (trước khi xoá phòng) và gọi hàm báo cho người trong lớp, kể cả khi job đóng phòng
// theo giờ kết thúc phiên.
func TestLivestreamEnd_BroadcastsSessionEnded_Postgres(t *testing.T) {
	f, svc, lk := newEndFixture(t)
	ctx := context.Background()
	var notified []uuid.UUID
	f.svc.SetSessionEndedBroadcaster(func(_ context.Context, s *model.LivestreamSession) { notified = append(notified, s.ID) })
	started, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.End(ctx, f.teacher, false, started.LivestreamID); err != nil {
		t.Fatal(err)
	}
	if len(lk.packets) != 1 || lk.packets[0].Topic != LiveTopicSessionEnded {
		t.Fatalf("phải phát đúng một gói session_ended: %+v", lk.packets)
	}
	var packet sessionEndedPacket
	if err := json.Unmarshal([]byte(lk.packets[0].Data), &packet); err != nil || packet.Type != LiveTopicSessionEnded || packet.SessionID != started.LivestreamID.String() {
		t.Fatalf("nội dung gói sai: %s (%v)", lk.packets[0].Data, err)
	}
	if len(notified) != 1 || notified[0] != started.LivestreamID {
		t.Fatalf("phải báo cho lớp đúng một lần: %v", notified)
	}

	// Job đóng phòng theo giờ: phiên live khác cũng báo.
	second, err := svc.StartNow(ctx, f.classID, f.teacher, false, dto.StartClassNowDTO{})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.EndAsSystem(ctx, second.LivestreamID); err != nil {
		t.Fatal(err)
	}
	if len(notified) != 2 || notified[1] != second.LivestreamID {
		t.Fatalf("EndAsSystem cũng phải báo: %v", notified)
	}
}

// NotifyEnded gửi sự kiện socket live_session_ended tới học viên, giảng viên và host của lớp, không gửi người ngoài lớp.
func TestNotifyEnded_ReachesClassMembersOnly_Postgres(t *testing.T) {
	f, _ := newClassSessionLiveRoomFixture(t)
	hub := socket.NewHub()
	go hub.Run()
	connect := func(id uuid.UUID) *socket.Client {
		c := socket.NewClient(id, nil, hub, nil)
		hub.Register <- c
		return c
	}
	outsider := f.user("Người ngoài lớp")
	student, teacher, out := connect(f.student), connect(f.teacher), connect(outsider)
	rooms := NewClassSessionLiveRoomService(f.db, f.svc, socket.NewNotifier(hub))
	live := f.session(model.LivestreamStatusEnded, 0, 10, false)

	rooms.NotifyEnded(context.Background(), &live)

	// Hub còn phát trạng thái online của người vừa kết nối: bỏ qua các sự kiện khác, chỉ xét live_session_ended.
	endedEvents := func(c *socket.Client, wait time.Duration) []map[string]string {
		var got []map[string]string
		deadline := time.After(wait)
		for {
			select {
			case raw := <-c.Send:
				var msg struct {
					Event   string
					Payload map[string]string
				}
				if json.Unmarshal(raw, &msg) == nil && msg.Event == SocketEventLiveSessionEnded {
					got = append(got, msg.Payload)
					return got
				}
			case <-deadline:
				return got
			}
		}
	}
	for name, c := range map[string]*socket.Client{"học viên": student, "giảng viên": teacher} {
		got := endedEvents(c, 3*time.Second)
		if len(got) != 1 || got[0]["session_id"] != live.ID.String() {
			t.Errorf("%s không nhận được live_session_ended đúng buổi: %v", name, got)
		}
	}
	if got := endedEvents(out, 300*time.Millisecond); len(got) != 0 {
		t.Errorf("người ngoài lớp không được nhận: %v", got)
	}
}
