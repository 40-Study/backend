package queue

// Mất kết nối RabbitMQ nhiều lần liên tiếp không được làm sập API. Trước đây handleReconnect dùng MỘT channel
// notifyConnClose cho mọi connection: amqp091 đóng channel đó khi connection đầu tiên đóng, connect() sau gắn
// channel đã đóng vào connection mới, rồi lần đóng kế tiếp thư viện close/send vào channel đã đóng -> panic
// ("close of closed channel" khi client tự đóng, "send on closed channel" khi broker cắt) và process thoát.
// Nhận từ channel đã đóng còn trả nil ngay, nên vòng reconnect chạy liên tục ("Connection lost: <nil>").
//
// Test chạy trên RabbitMQ thật (RABBITMQ_* như test concurrency). RABBITMQ_MGMT_URL (vd http://localhost:15672)
// bật thêm ca broker chủ động cắt kết nối qua management API, đúng tình huống QA gặp.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"
	"study.com/v1/internal/testutil/pgtest"
)

// requireMgmtURL: thiếu RABBITMQ_MGMT_URL thì SKIP ở local nhưng FAIL khi CI=true (CI có management API), cùng quy ước
// pgtest.MissingDBAction, để CI không bao giờ "xanh" nhờ bỏ qua ca broker cắt kết nối.
func requireMgmtURL(t *testing.T) {
	t.Helper()
	if pgtest.MissingDBAction(os.Getenv("CI")) == "fail" {
		t.Fatal("CI=true nhưng RABBITMQ_MGMT_URL chưa đặt: cần management API để broker cắt kết nối")
	}
	t.Skip("RABBITMQ_MGMT_URL chưa đặt: bỏ qua ca broker cắt kết nối")
}

func newReconnectTestService(t *testing.T) *RabbitMQService {
	t.Helper()
	cfg := testRabbitConfig()
	probe, err := amqp.Dial(buildAMQPURL(cfg))
	if err != nil {
		msg := fmt.Sprintf("không kết nối được RabbitMQ %s:%s (%v)", cfg.RabbitMQHost, cfg.RabbitMQPort, err)
		if pgtest.MissingDBAction(os.Getenv("CI")) == "fail" {
			t.Fatalf("CI=true nhưng %s", msg)
		}
		t.Skip(msg + ": bỏ qua test tích hợp")
	}
	_ = probe.Close()

	svc, err := NewRabbitMQService(cfg)
	if err != nil {
		t.Fatalf("NewRabbitMQService: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func currentConn(svc *RabbitMQService) *amqp.Connection {
	svc.mu.RLock()
	defer svc.mu.RUnlock()
	return svc.conn
}

// waitForNewConn chờ service thay old bằng một connection mới đang mở.
func waitForNewConn(t *testing.T, svc *RabbitMQService, old *amqp.Connection) *amqp.Connection {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if c := currentConn(svc); c != nil && c != old && !c.IsClosed() {
			return c
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("service không kết nối lại sau 20s")
	return nil
}

// assertStable: sau khi kết nối lại, service phải GIỮ connection đó (không lặp reconnect khi không có gì hỏng).
func assertStable(t *testing.T, svc *RabbitMQService, conn *amqp.Connection) {
	t.Helper()
	time.Sleep(4 * time.Second)
	if c := currentConn(svc); c != conn || c.IsClosed() {
		t.Fatal("connection bị thay dù không mất kết nối: vòng reconnect đang chạy liên tục")
	}
}

func assertPublishWorks(t *testing.T, svc *RabbitMQService) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Exchange mặc định "" luôn tồn tại; routing key không khớp queue nào thì broker bỏ message, không lỗi.
	if err := svc.PublishMessage(ctx, "", "test.reconnect.nowhere", map[string]string{"ping": "1"}); err != nil {
		t.Fatalf("publish sau reconnect lỗi: %v", err)
	}
}

func TestRabbitMQService_ClientSideDropReconnectsRepeatedlyWithoutPanic(t *testing.T) {
	svc := newReconnectTestService(t)

	conn := currentConn(svc)
	for i := 1; i <= 3; i++ {
		if err := conn.Close(); err != nil {
			t.Fatalf("lần %d: đóng connection: %v", i, err)
		}
		conn = waitForNewConn(t, svc, conn)
	}
	assertStable(t, svc, conn)
	assertPublishWorks(t, svc)
}

// closeAllBrokerConnections cắt mọi connection của user test từ phía broker (management API).
func closeAllBrokerConnections(t *testing.T, mgmtURL string) int {
	t.Helper()
	cfg := testRabbitConfig()
	client := &http.Client{Timeout: 5 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, mgmtURL+"/api/connections", nil)
	req.SetBasicAuth(cfg.RabbitMQUser, cfg.RabbitMQPassword)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("liệt kê connection: %v", err)
	}
	defer resp.Body.Close()
	var conns []struct {
		Name string `json:"name"`
		User string `json:"user"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&conns); err != nil {
		t.Fatalf("đọc danh sách connection: %v", err)
	}
	closed := 0
	for _, c := range conns {
		if c.User != cfg.RabbitMQUser {
			continue
		}
		del, _ := http.NewRequest(http.MethodDelete, mgmtURL+"/api/connections/"+url.PathEscape(c.Name), nil)
		del.SetBasicAuth(cfg.RabbitMQUser, cfg.RabbitMQPassword)
		if r, err := client.Do(del); err == nil {
			r.Body.Close()
			closed++
		}
	}
	return closed
}

func TestRabbitMQService_BrokerForcedCloseReconnectsRepeatedlyWithoutPanic(t *testing.T) {
	mgmtURL := os.Getenv("RABBITMQ_MGMT_URL")
	if mgmtURL == "" {
		requireMgmtURL(t)
	}
	svc := newReconnectTestService(t)

	conn := currentConn(svc)
	for i := 1; i <= 3; i++ {
		// Management API có thể chưa thấy connection vừa mở: thử lại tới khi cắt được.
		deadline := time.Now().Add(10 * time.Second)
		for closeAllBrokerConnections(t, mgmtURL) == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("lần %d: management API không thấy connection nào để cắt", i)
			}
			time.Sleep(500 * time.Millisecond)
		}
		conn = waitForNewConn(t, svc, conn)
	}
	assertStable(t, svc, conn)
	assertPublishWorks(t, svc)
}

// Sau khi broker cắt kết nối và service kết nối lại, consumer đã đăng ký trước đó phải tiếp tục nhận message: channel
// consumer chết cùng connection cũ, nên service phải khai báo lại topology và mở lại consumer trên connection mới.
// Trước đây consumer chỉ thoát vòng lặp và không ai nhận message nữa dù API không sập.
func TestRabbitMQService_ConsumerKeepsReceivingAfterBrokerForcedReconnect(t *testing.T) {
	mgmtURL := os.Getenv("RABBITMQ_MGMT_URL")
	if mgmtURL == "" {
		requireMgmtURL(t)
	}
	svc := newReconnectTestService(t)

	suffix := uuid.NewString()[:8]
	exchange, queue, key := "test.reconnect."+suffix, "test.reconnect."+suffix+".q", "test.reconnect."+suffix+".k"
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

	publishAndExpect := func(round string) {
		t.Helper()
		// Publish có thể rơi vào khoảnh khắc channel chung vừa đổi: thử lại tới khi gửi được.
		deadline := time.Now().Add(10 * time.Second)
		for {
			pctx, pcancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := svc.PublishMessage(pctx, exchange, key, map[string]string{"round": round})
			pcancel()
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %s: publish lỗi: %v", round, err)
			}
			time.Sleep(200 * time.Millisecond)
		}
		select {
		case got := <-received:
			if got != round {
				t.Fatalf("round %s: consumer nhận %q", round, got)
			}
		case <-time.After(15 * time.Second):
			t.Fatalf("round %s: consumer không nhận message sau 15s (consumer không được đăng ký lại sau reconnect)", round)
		}
	}

	publishAndExpect("before")
	conn := currentConn(svc)
	for i := 1; i <= 2; i++ {
		deadline := time.Now().Add(10 * time.Second)
		for closeAllBrokerConnections(t, mgmtURL) == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("lần %d: management API không thấy connection nào để cắt", i)
			}
			time.Sleep(500 * time.Millisecond)
		}
		conn = waitForNewConn(t, svc, conn)
		publishAndExpect(fmt.Sprintf("after-%d", i))
	}
}

// queueConsumerCount đọc số consumer của queue qua management API (chờ tới khi số liệu ổn định bằng want).
func queueConsumerCount(t *testing.T, mgmtURL, queue string) int {
	t.Helper()
	cfg := testRabbitConfig()
	req, _ := http.NewRequest(http.MethodGet, mgmtURL+"/api/queues/"+url.PathEscape(cfg.RabbitMQVHost)+"/"+url.PathEscape(queue), nil)
	req.SetBasicAuth(cfg.RabbitMQUser, cfg.RabbitMQPassword)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("đọc queue %s: %v", queue, err)
	}
	defer resp.Body.Close()
	var q struct {
		Consumers int `json:"consumers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&q); err != nil {
		t.Fatalf("giải mã queue %s: %v", queue, err)
	}
	return q.Consumers
}

// Consumer vừa mở trên connection hiện tại (ConsumeMessages chạy ngay sau connect, trước lượt phát lại) không được
// bị restoreAfterReconnect mở trùng: trước đây phát lại mở thêm một consumer, hai goroutine cùng tiêu thụ một queue và
// mọi lần reconnect sau đều nhân đôi.
func TestRabbitMQService_RestoreSkipsConsumerAlreadyLiveOnCurrentConnection(t *testing.T) {
	mgmtURL := os.Getenv("RABBITMQ_MGMT_URL")
	if mgmtURL == "" {
		t.Skip("RABBITMQ_MGMT_URL chưa đặt: cần management API để đếm consumer")
	}
	svc := newReconnectTestService(t)

	suffix := uuid.NewString()[:8]
	exchange, queue, key := "test.restore."+suffix, "test.restore."+suffix+".q", "test.restore."+suffix+".k"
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
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := svc.ConsumeMessages(ctx, queue, func(context.Context, []byte) error { return nil }); err != nil {
		t.Fatalf("ConsumeMessages: %v", err)
	}

	// Lượt phát lại chạy trên đúng connection consumer vừa mở (tình huống ConsumeMessages chen giữa connect và restore).
	svc.restoreAfterReconnect()

	// Management API cập nhật số liệu theo chu kỳ: chờ số ổn định rồi mới kết luận.
	deadline := time.Now().Add(15 * time.Second)
	n := 0
	for time.Now().Before(deadline) {
		if n = queueConsumerCount(t, mgmtURL, queue); n >= 1 {
			time.Sleep(6 * time.Second)
			n = queueConsumerCount(t, mgmtURL, queue)
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if n != 1 {
		t.Fatalf("queue có %d consumer, muốn đúng 1 (phát lại không được mở trùng)", n)
	}
}
