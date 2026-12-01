package service

// Phát realtime trong phòng live (Postgres thật): bảng khoá vẫn cho host/giáo viên lớp phát sự kiện; version snapshot
// do server giữ; gói chat mới mang người gửi, và ghim/bỏ ghim/xoá có sự kiện riêng.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestWhiteboardBroadcast_LockedBoardStillCarriesModeratorEvents(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, true)
	wb := NewWhiteboardService(repository.NewWhiteboardRepository(f.db), repository.NewLivestreamRepository(f.db), nil, f.svc)
	ev := dto.WhiteboardEventDTO{Type: "draw", Action: "add", Payload: `{"x":1}`}

	for name, uid := range map[string]uuid.UUID{"host": f.host, "giáo viên lớp": f.teacher} {
		if err := wb.BroadcastEvent(ctx, uid, s.ID, ev, f.lk); err != nil {
			t.Fatalf("%s phát khi bảng khoá: %v", name, err)
		}
		if p := f.lk.nextPacket(t); p.Topic != "whiteboard" {
			t.Fatalf("%s: topic = %s", name, p.Topic)
		}
	}

	// Học sinh: vẫn bị bỏ qua khi bảng khoá (hành vi cũ, không lỗi).
	if err := wb.BroadcastEvent(ctx, f.student, s.ID, ev, f.lk); err != nil {
		t.Fatalf("học sinh phát khi bảng khoá: err = %v, muốn nil (bỏ qua)", err)
	}
	f.lk.noPacket(t)
}

func TestWhiteboardSaveSnapshot_ServerOwnsVersion(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	wb := NewWhiteboardService(repository.NewWhiteboardRepository(f.db), repository.NewLivestreamRepository(f.db), nil, f.svc)

	for i, clientVersion := range []int{42, 0, 7} {
		req := dto.WhiteboardSnapshotDTO{SessionID: s.ID.String(), Elements: []any{i}, AppState: map[string]any{}, Version: clientVersion}
		if err := wb.SaveSnapshot(ctx, f.student, req); err != nil {
			t.Fatalf("lưu lần %d: %v", i+1, err)
		}
		got, err := wb.GetSnapshot(ctx, f.student, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != i+1 {
			t.Fatalf("sau lần lưu %d (client gửi %d): version = %d, muốn %d", i+1, clientVersion, got.Version, i+1)
		}
	}
}

func TestChatBroadcast_PacketsCarrySenderAndModerationEvents(t *testing.T) {
	f := newLiveRoomFixture(t)
	ctx := context.Background()
	s := f.session(model.LivestreamStatusLive, -time.Minute, 100, false)
	chat := NewChatService(repository.NewChatMessageRepository(f.db), repository.NewAnalyticsRepository(f.db),
		repository.NewLivestreamRepository(f.db), f.lk, f.svc)

	msg, err := chat.SendMessage(ctx, f.student, dto.SendChatMessageDTO{SessionID: s.ID.String(), Message: "xin chào"})
	if err != nil {
		t.Fatal(err)
	}
	p := f.lk.nextPacket(t)
	var pushed map[string]any
	if err := json.Unmarshal([]byte(p.Data), &pushed); err != nil || p.Topic != ChatTopicMessage {
		t.Fatalf("gói chat: topic %s, %v", p.Topic, err)
	}
	want := map[string]any{"id": msg.ID.String(), "message": "xin chào", "user_id": f.student.String(),
		"user_name": f.studentFullName, "is_pinned": false, "session_id": s.ID.String()}
	for k, v := range want {
		if pushed[k] != v {
			t.Errorf("gói chat %s = %v, muốn %v", k, pushed[k], v)
		}
	}
	if pushed["created_at"] == "" || pushed["created_at"] == nil || pushed["timestamp"] == nil {
		t.Errorf("gói chat thiếu created_at/timestamp: %v", pushed)
	}

	steps := []struct {
		run      func() error
		event    string
		isPinned bool
	}{
		{func() error { return chat.PinMessage(ctx, f.host, msg.ID) }, ChatEventPinned, true},
		{func() error { return chat.UnPinMessage(ctx, f.teacher, msg.ID) }, ChatEventUnpinned, false},
		{func() error { return chat.DeleteMessage(ctx, f.host, msg.ID) }, ChatEventDeleted, false},
	}
	for _, st := range steps {
		if err := st.run(); err != nil {
			t.Fatalf("%s: %v", st.event, err)
		}
		p := f.lk.nextPacket(t)
		var ev chatEventPacket
		if err := json.Unmarshal([]byte(p.Data), &ev); err != nil || p.Topic != ChatTopicEvent {
			t.Fatalf("%s: topic %s, %v", st.event, p.Topic, err)
		}
		if ev.Type != st.event || ev.MessageID != msg.ID || ev.SessionID != s.ID || ev.IsPinned != st.isPinned ||
			ev.IsDeleted != (st.event == ChatEventDeleted) {
			t.Errorf("sự kiện sai: %+v, muốn type=%s is_pinned=%v", ev, st.event, st.isPinned)
		}
	}

	// Học sinh không có quyền ghim: không phát gì.
	other, _ := chat.SendMessage(ctx, f.student, dto.SendChatMessageDTO{SessionID: s.ID.String(), Message: "tin 2"})
	f.lk.nextPacket(t)
	if err := chat.PinMessage(ctx, f.student, other.ID); err == nil {
		t.Fatal("học sinh ghim được tin")
	}
	f.lk.noPacket(t)
}
