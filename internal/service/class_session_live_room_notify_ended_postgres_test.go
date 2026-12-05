package service

// NotifyEnded (Postgres thật, hub socket thật): sự kiện live_session_ended tới học viên và giảng viên của lớp, không tới người ngoài.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/socket"
)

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

	// Hub còn phát trạng thái online của người vừa kết nối: bỏ qua sự kiện khác, chỉ xét live_session_ended.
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
					return append(got, msg.Payload)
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
