package queue

// Hai đường tự hồi phục của RabbitMQService, trên RabbitMQ thật (RABBITMQ_* như test reconnect; CI=true thiếu broker
// thì FAIL):
//   - lỗi cấp channel (publish vào exchange không tồn tại -> 404) đóng riêng channel publish dùng chung trong khi
//     connection vẫn sống: service phải mở lại channel đó, không để mọi publish sau trả ErrClosed;
//   - panic trong bước khôi phục sau reconnect: recover phải theo dõi lại CHÍNH connection đang sống (không mở
//     connection thứ hai chồng lên) và chạy lại bước khôi phục để consumer nhận message tiếp.

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
)

func currentPublishChannel(svc *RabbitMQService) *amqp.Channel {
	svc.mu.RLock()
	defer svc.mu.RUnlock()
	return svc.channel
}

func TestRabbitMQService_PublishChannelReopensAfterChannelLevelError(t *testing.T) {
	svc := newReconnectTestService(t)
	conn, ch := currentConn(svc), currentPublishChannel(svc)

	// Publish không chờ trả lời nên trả nil; broker đóng channel bằng 404 NOT_FOUND ngay sau đó.
	missing := "test.missing." + uuid.NewString()[:8]
	if err := svc.PublishMessage(context.Background(), missing, "k", map[string]string{"x": "1"}); err != nil {
		t.Fatalf("publish vào exchange không tồn tại: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for {
		if c := currentPublishChannel(svc); c != ch && c != nil && !c.IsClosed() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("channel publish không được mở lại sau lỗi 404 (cũ đóng=%v)", ch.IsClosed())
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !ch.IsClosed() {
		t.Fatal("channel cũ chưa đóng: test không tái hiện được lỗi cấp channel")
	}
	if c := currentConn(svc); c != conn || c.IsClosed() {
		t.Fatal("lỗi cấp channel không được làm đổi connection")
	}
	assertPublishWorks(t, svc)
}

func TestRabbitMQService_PanicDuringRestoreKeepsLiveConnectionAndRestores(t *testing.T) {
	svc := newReconnectTestService(t)

	suffix := uuid.NewString()[:8]
	exchange, queue, key := "test.panic."+suffix, "test.panic."+suffix+".q", "test.panic."+suffix+".k"
	if err := svc.SetupQueue(exchange, queue, key); err != nil {
		t.Fatalf("SetupQueue: %v", err)
	}
	t.Cleanup(func() {
		cleanup, err := amqp.Dial(buildAMQPURL(testRabbitConfig()))
		if err != nil {
			return
		}
		defer cleanup.Close()
		if ch, err := cleanup.Channel(); err == nil {
			_, _ = ch.QueueDelete(queue, false, false, false)
			_ = ch.ExchangeDelete(exchange, false, false)
		}
	})

	// Lần khai báo thứ 2 (lượt khôi phục đầu sau reconnect) panic; các lần sau ghi lại connection được khôi phục.
	var calls atomic.Int32
	var panicConn, restoredConn atomic.Pointer[amqp.Connection]
	if err := svc.registry.rememberTopology("test.panic."+suffix, func() error {
		switch calls.Add(1) {
		case 1:
		case 2:
			panicConn.Store(currentConn(svc))
			panic("injected restore panic")
		default:
			restoredConn.CompareAndSwap(nil, currentConn(svc))
		}
		return nil
	}); err != nil {
		t.Fatalf("rememberTopology: %v", err)
	}

	received := make(chan string, 16)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := svc.ConsumeMessages(ctx, queue, func(_ context.Context, body []byte) error {
		var msg map[string]string
		_ = json.Unmarshal(body, &msg)
		received <- msg["round"]
		return nil
	}); err != nil {
		t.Fatalf("ConsumeMessages: %v", err)
	}

	if err := currentConn(svc).Close(); err != nil {
		t.Fatalf("đóng connection: %v", err)
	}

	deadline := time.Now().Add(30 * time.Second)
	for restoredConn.Load() == nil {
		if time.Now().After(deadline) {
			t.Fatalf("bước khôi phục không chạy lại sau panic (số lần khai báo=%d)", calls.Load())
		}
		time.Sleep(100 * time.Millisecond)
	}
	live := panicConn.Load()
	if live == nil || restoredConn.Load() != live {
		t.Fatal("khôi phục sau panic chạy trên connection khác connection đang sống lúc panic")
	}
	// Không có connection thứ hai: service vẫn giữ đúng connection lúc panic và nó còn mở.
	time.Sleep(2 * time.Second)
	if c := currentConn(svc); c != live || c.IsClosed() {
		t.Fatal("recover mở connection thứ hai chồng lên connection đang sống")
	}

	// Consumer được mở lại trên connection đó và channel publish đã sẵn sàng.
	deadline = time.Now().Add(10 * time.Second)
	for {
		pctx, pcancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := svc.PublishMessage(pctx, exchange, key, map[string]string{"round": "after-panic"})
		pcancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("publish sau khôi phục lỗi: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	select {
	case got := <-received:
		if got != "after-panic" {
			t.Fatalf("consumer nhận %q", got)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("consumer không nhận message sau khi khôi phục từ panic")
	}
}

// Service đang đóng thì nhánh recover không theo dõi/kết nối lại gì (không cần broker).
func TestConnectionToWatchAfterPanic_ClosingReturnsNil(t *testing.T) {
	svc := &RabbitMQService{isClosing: true, connNotify: make(chan *amqp.Error, 1)}
	if svc.connectionToWatchAfterPanic() != nil {
		t.Fatal("service đang đóng nhưng recover vẫn trả connection để theo dõi")
	}
}
