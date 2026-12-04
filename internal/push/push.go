// Package push gửi thông báo ra thiết bị (điện thoại, trình duyệt) qua Firebase Cloud Messaging.
//
// Mọi thông báo realtime đã đi qua socket.Notifier.SendNotification (các caller đã lọc theo cài đặt push_* của người
// nhận trước khi gọi). Service ở đây cắm vào Notifier làm socket.PushSender: mỗi lần Notifier phát sự kiện
// "notification" cho một người thì cũng xếp một push cho các thiết bị của người đó. Gửi chạy nền qua hàng đợi có giới
// hạn để request/job tạo thông báo không phải chờ FCM.
package push

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

// Message là nội dung một push.
type Message struct {
	Title string
	Body  string
	// Data đi kèm (FCM chỉ nhận chuỗi): client dùng để mở đúng màn hình khi người dùng bấm thông báo.
	Data map[string]string
}

// Sender gửi một Message tới nhiều token. invalid là các token FCM báo không còn dùng được (app bị gỡ, token hết hạn)
// để xoá khỏi DB; err là lỗi của cả lần gửi (mạng, cấu hình).
type Sender interface {
	Send(ctx context.Context, tokens []string, msg Message) (invalid []string, err error)
}

const (
	// queueSize đủ cho một lần broadcast tới cả nghìn người (mỗi người một job).
	queueSize   = 10000
	workerCount = 4
	sendTimeout = 15 * time.Second
)

type job struct {
	userID uuid.UUID
	msg    Message
}

// Service xếp hàng và gửi push. Tạo bằng NewService, dừng bằng Close.
type Service struct {
	tokens repository.DeviceTokenRepositoryInterface
	sender Sender
	queue  chan job
	wg     sync.WaitGroup
	once   sync.Once
	// dropped: số push bị bỏ vì hàng đợi đầy (log thưa để không ngập log khi broadcast lớn).
	dropped atomic.Int64
}

func NewService(tokens repository.DeviceTokenRepositoryInterface, sender Sender) *Service {
	s := &Service{tokens: tokens, sender: sender, queue: make(chan job, queueSize)}
	for i := 0; i < workerCount; i++ {
		s.wg.Add(1)
		go s.worker()
	}
	return s
}

// PushNotification (socket.PushSender) xếp push cho payload. Hàng đợi đầy thì bỏ push này (thông báo in-app vẫn còn).
func (s *Service) PushNotification(userID uuid.UUID, p socket.NotificationPayload) {
	s.Enqueue(userID, MessageFromPayload(p))
}

// Enqueue xếp một push cho userID, không chặn.
func (s *Service) Enqueue(userID uuid.UUID, msg Message) {
	defer func() {
		// Gửi vào channel đã đóng (máy chủ đang dừng) thì bỏ qua.
		_ = recover()
	}()
	select {
	case s.queue <- job{userID: userID, msg: msg}:
	default:
		if n := s.dropped.Add(1); n == 1 || n%1000 == 0 {
			log.Printf("[push] hàng đợi đầy, đã bỏ %d push", n)
		}
	}
}

// Close ngừng nhận push mới và chờ các push đã xếp gửi xong tối đa wait.
func (s *Service) Close(wait time.Duration) {
	s.once.Do(func() { close(s.queue) })
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(wait):
	}
}

func (s *Service) worker() {
	defer s.wg.Done()
	for j := range s.queue {
		s.deliver(j)
	}
}

func (s *Service) deliver(j job) {
	byUser, err := s.tokens.TokensByUserIDs([]uuid.UUID{j.userID})
	if err != nil {
		log.Printf("[push] không đọc được token của %s: %v", j.userID, err)
		return
	}
	tokens := byUser[j.userID]
	if len(tokens) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
	defer cancel()
	invalid, err := s.sender.Send(ctx, tokens, j.msg)
	if err != nil {
		log.Printf("[push] gửi cho %s lỗi: %v", j.userID, err)
	}
	if len(invalid) > 0 {
		if err := s.tokens.DeleteTokens(invalid); err != nil {
			log.Printf("[push] không xoá được %d token hỏng: %v", len(invalid), err)
		}
	}
}

// MessageFromPayload dựng push từ sự kiện "notification" của WebSocket: cùng tiêu đề/nội dung, data mang id, loại và
// đối tượng liên quan (giống payload WebSocket) để client điều hướng.
func MessageFromPayload(p socket.NotificationPayload) Message {
	data := map[string]string{
		"notification_type": p.NotificationType,
	}
	if p.ID != uuid.Nil {
		data["notification_id"] = p.ID.String()
	}
	if p.ReferenceType != nil && *p.ReferenceType != "" {
		data["reference_type"] = *p.ReferenceType
	}
	if p.ReferenceID != nil && *p.ReferenceID != uuid.Nil {
		data["reference_id"] = p.ReferenceID.String()
	}
	if p.CreatedAt != "" {
		data["created_at"] = p.CreatedAt
	}
	if len(p.Data) > 0 && json.Valid(p.Data) && string(p.Data) != "null" {
		data["data"] = string(p.Data)
	}
	return Message{Title: p.Title, Body: p.Content, Data: data}
}
