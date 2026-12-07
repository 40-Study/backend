package service

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

type pushRecorder struct {
	mu    sync.Mutex
	users map[uuid.UUID]int
}

func (r *pushRecorder) PushNotification(userID uuid.UUID, _ socket.NotificationPayload) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.users[userID]++
}

type noticeRecorder struct {
	mu    sync.Mutex
	users map[uuid.UUID]int
}

func (r *noticeRecorder) UpsertConversationMessageNotice(userID, _ uuid.UUID, _, _ string, _ []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.users[userID]++
	return nil
}

func (r *noticeRecorder) MarkConversationMessageNoticesRead(uuid.UUID, uuid.UUID) error { return nil }

// Tin DM/nhóm phải push cho người nhận không tắt tiếng và không đang mở hội thoại, kể cả khi họ còn kết nối WebSocket
// (tab nền / màn hình khác). Người offline còn có thông báo new_message trong hộp thông báo; người online thì không.
func TestNewMessagePush_OnlineButNotViewingStillGetsPush(t *testing.T) {
	hub := socket.NewHub()
	go hub.Run()
	notifier := socket.NewNotifier(hub)
	pushes := &pushRecorder{users: map[uuid.UUID]int{}}
	notifier.SetPushSender(pushes)

	convID := uuid.New()
	channel := "conversation:" + convID.String()
	offline, muted, idle, viewing := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, u := range []struct {
		id        uuid.UUID
		subscribe bool
	}{{idle, false}, {viewing, true}} {
		c := socket.NewClient(u.id, nil, hub, nil)
		hub.Register <- c
		if u.subscribe {
			hub.SubscribeToChannel(c, channel)
		}
	}
	for deadline := time.Now().Add(2 * time.Second); !hub.IsUserOnline(idle) || !hub.IsUserOnline(viewing); {
		if time.Now().After(deadline) {
			t.Fatal("hub chưa đăng ký client")
		}
		time.Sleep(5 * time.Millisecond)
	}

	notices := &noticeRecorder{users: map[uuid.UUID]int{}}
	svc := &ConversationService{notifier: notifier}
	svc.SetMessageNoticeStore(notices)

	sender, content := uuid.New(), "mai học nhé"
	msg := dto.MessageResponse{ID: uuid.New(), ConversationID: convID, SenderID: &sender, SenderName: "gv", Content: &content}
	for _, p := range []repository.ParticipantRecipient{
		{UserID: offline}, {UserID: muted, IsMuted: true}, {UserID: idle}, {UserID: viewing},
	} {
		svc.recordNewMessageNotice(p, msg, content)
	}

	cases := []struct {
		name                 string
		id                   uuid.UUID
		wantPush, wantNotice int
	}{
		{"offline", offline, 1, 1},
		{"online nhưng không mở hội thoại", idle, 1, 0},
		{"tắt tiếng", muted, 0, 0},
		{"đang mở hội thoại", viewing, 0, 0},
	}
	for _, c := range cases {
		if got := pushes.users[c.id]; got != c.wantPush {
			t.Errorf("%s: %d push, muốn %d", c.name, got, c.wantPush)
		}
		if got := notices.users[c.id]; got != c.wantNotice {
			t.Errorf("%s: %d thông báo new_message, muốn %d", c.name, got, c.wantNotice)
		}
	}
}
