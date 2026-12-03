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

	amqp "github.com/rabbitmq/amqp091-go"
	"study.com/v1/internal/testutil/pgtest"
)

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
		t.Skip("RABBITMQ_MGMT_URL chưa đặt: bỏ qua ca broker cắt kết nối")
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
