package service

// Cài đặt thông báo phải có tác dụng khi gửi: push_* tắt thì SendNotification không phát sự kiện WebSocket
// "notification" cho loại tương ứng (bản ghi in-app vẫn lưu), còn thông báo hệ thống/bảo mật luôn được đẩy.
// Đồng thời PUT lần đầu với giá trị false phải được lưu thật (cột default:true). Postgres thật + hub thật.

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

// onlineTestClient đăng ký một kết nối giả của userID vào hub và chờ hub ghi nhận online.
func onlineTestClient(t *testing.T, hub *socket.Hub, userID uuid.UUID) *socket.Client {
	t.Helper()
	c := &socket.Client{ID: uuid.New(), UserID: userID, Hub: hub, Send: make(chan []byte, 64)}
	hub.Register <- c
	deadline := time.Now().Add(2 * time.Second)
	for !hub.IsUserOnline(userID) {
		if time.Now().After(deadline) {
			t.Fatalf("hub chưa ghi nhận user %s online", userID)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return c
}

// drainEvents lấy hết gói đang chờ của client, trả payload thô của các gói có event cho trước.
func drainEvents(c *socket.Client, event string) []json.RawMessage {
	var out []json.RawMessage
	for {
		select {
		case raw := <-c.Send:
			var m struct {
				Event   string          `json:"event"`
				Payload json.RawMessage `json:"payload"`
			}
			if json.Unmarshal(raw, &m) == nil && m.Event == event {
				out = append(out, m.Payload)
			}
		default:
			return out
		}
	}
}

func TestNotificationSettings_PushTatThiKhongDayRealtime_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	hub := socket.NewHub()
	go hub.Run()
	svc := NewNotificationService(repository.NewNotificationRepository(f.db), socket.NewNotifier(hub))

	optedOut, defaults := f.user("push-off"), f.user("push-default")
	off := false
	// PUT lần đầu (chưa có dòng) với false phải lưu false, không bị default:true của cột nuốt mất.
	resp, err := svc.UpdateSettings(optedOut.ID, dto.UpdateNotificationSettingsDTO{PushCourseUpdates: &off, PushAchievements: &off})
	if err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if resp.PushCourseUpdates || resp.PushAchievements {
		t.Fatalf("phản hồi PUT phải có push_course_updates=false, push_achievements=false: %+v", resp)
	}
	got, err := svc.GetSettings(optedOut.ID)
	if err != nil || got.PushCourseUpdates || got.PushAchievements || !got.PushQuizReminders {
		t.Fatalf("GET sau PUT lần đầu phải giữ false (và các cột khác mặc định): %+v err=%v", got, err)
	}

	offC, defC := onlineTestClient(t, hub, optedOut.ID), onlineTestClient(t, hub, defaults.ID)
	drainEvents(offC, "")
	drainEvents(defC, "")
	both := []uuid.UUID{optedOut.ID, defaults.ID}

	send := func(ntype string) {
		t.Helper()
		if err := svc.SendNotification(dto.CreateNotificationDTO{Title: "t-" + ntype, Content: "c", NotificationType: ntype, UserIDs: both}); err != nil {
			t.Fatalf("SendNotification %s: %v", ntype, err)
		}
	}
	countRecords := func(userID uuid.UUID, ntype string) int64 {
		var n int64
		f.db.Table("notifications").Where("user_id = ? AND notification_type = ?", userID, ntype).Count(&n)
		return n
	}

	for _, ntype := range []string{"course_update", "achievement"} {
		send(ntype)
		if n := len(drainEvents(offC, socket.EventNotification)); n != 0 {
			t.Errorf("%s: người đã tắt vẫn nhận %d sự kiện realtime", ntype, n)
		}
		if n := len(drainEvents(defC, socket.EventNotification)); n != 1 {
			t.Errorf("%s: người dùng mặc định phải nhận 1 sự kiện realtime, nhận %d", ntype, n)
		}
		if countRecords(optedOut.ID, ntype) != 1 || countRecords(defaults.ID, ntype) != 1 {
			t.Errorf("%s: bản ghi in-app phải được lưu cho cả hai người", ntype)
		}
	}

	// push_promotions mặc định false: người chưa lưu cài đặt không nhận realtime khuyến mãi.
	send("promotion")
	if n := len(drainEvents(defC, socket.EventNotification)); n != 0 {
		t.Errorf("promotion: người dùng mặc định (push_promotions=false) vẫn nhận %d sự kiện", n)
	}
	drainEvents(offC, "")

	// Thông báo hệ thống/tài khoản không bị cài đặt nào chặn.
	send("system")
	if a, b := len(drainEvents(offC, socket.EventNotification)), len(drainEvents(defC, socket.EventNotification)); a != 1 || b != 1 {
		t.Errorf("system phải luôn được đẩy cho cả hai người, nhận %d và %d", a, b)
	}
}
