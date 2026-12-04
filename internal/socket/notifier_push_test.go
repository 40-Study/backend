package socket

import (
	"testing"

	"github.com/google/uuid"
)

type recordingPush struct {
	users []uuid.UUID
	items []NotificationPayload
}

func (r *recordingPush) PushNotification(userID uuid.UUID, p NotificationPayload) {
	r.users = append(r.users, userID)
	r.items = append(r.items, p)
}

func TestNotifierForwardsNotificationsToPushSender(t *testing.T) {
	n := NewNotifier(NewHub())
	rec := &recordingPush{}
	n.SetPushSender(rec)

	user := uuid.New()
	n.NotifyNewNotification(user, uuid.New(), "Nhắc lịch", "Lớp bắt đầu sau 15 phút", "lesson_reminder", nil, nil)
	n.PushOnly(user, NotificationPayload{Title: "Tin nhắn mới", NotificationType: "new_message"})

	if len(rec.items) != 2 || rec.users[0] != user || rec.items[0].Title != "Nhắc lịch" || rec.items[1].NotificationType != "new_message" {
		t.Fatalf("push nhận sai: %+v", rec.items)
	}
	// Sự kiện không phải "notification" (chat, khoá học...) không sinh push.
	n.SendToUser(user, EventConversationNewMessage, map[string]string{"x": "y"})
	if len(rec.items) != 2 {
		t.Fatalf("sự kiện khác không được push, có %d", len(rec.items))
	}
}

func TestNotifierWithoutPushSenderIsNoop(t *testing.T) {
	n := NewNotifier(NewHub())
	n.NotifyNewNotification(uuid.New(), uuid.New(), "t", "c", "system", nil, nil)
	n.PushOnly(uuid.New(), NotificationPayload{Title: "t"})
	var nilNotifier *Notifier
	nilNotifier.PushOnly(uuid.New(), NotificationPayload{Title: "t"})
}
