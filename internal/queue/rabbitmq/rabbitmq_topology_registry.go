package queue

import (
	"context"
	"log"
	"sync"

	amqp "github.com/rabbitmq/amqp091-go"
)

// consumerSpec: đủ thông tin để mở lại một consumer trên connection mới.
type consumerSpec struct {
	ctx     context.Context
	queue   string
	handler func(context.Context, []byte) error
	// conn: connection mà consumer đang chạy trên đó (đặt bởi startConsumer, đọc/ghi khi giữ consumerMu). Phát lại
	// sau reconnect bỏ qua spec đã sống trên connection hiện tại để không mở trùng.
	conn *amqp.Connection
}

// topologyRegistry nhớ các lệnh khai báo topology (theo key, không trùng, đúng thứ tự đăng ký: exchange phải có
// trước delay queue bind vào nó) và các consumer, để phát lại sau mỗi lần reconnect.
type topologyRegistry struct {
	mu        sync.Mutex
	order     []string
	declare   map[string]func() error
	consumers []*consumerSpec
}

// rememberTopology chạy declare ngay; thành công thì ghi nhớ để phát lại. Cùng key gọi lại (vd service gọi
// SetupQueue mỗi request) vẫn khai báo lại nhưng không ghi trùng.
func (t *topologyRegistry) rememberTopology(key string, declare func() error) error {
	if err := declare(); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.declare == nil {
		t.declare = map[string]func() error{}
	}
	if _, ok := t.declare[key]; !ok {
		t.order = append(t.order, key)
	}
	t.declare[key] = declare
	return nil
}

func (t *topologyRegistry) rememberConsumer(spec *consumerSpec) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.consumers = append(t.consumers, spec)
}

func (t *topologyRegistry) forgetConsumer(spec *consumerSpec) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for i, c := range t.consumers {
		if c == spec {
			t.consumers = append(t.consumers[:i], t.consumers[i+1:]...)
			return
		}
	}
}

// snapshot trả bản sao topology (đúng thứ tự) và consumer còn sống; consumer có ctx đã huỷ bị bỏ khỏi registry.
func (t *topologyRegistry) snapshot() ([]func() error, []*consumerSpec) {
	t.mu.Lock()
	defer t.mu.Unlock()
	declares := make([]func() error, 0, len(t.order))
	for _, key := range t.order {
		declares = append(declares, t.declare[key])
	}
	alive := t.consumers[:0]
	for _, c := range t.consumers {
		if c.ctx.Err() == nil {
			alive = append(alive, c)
		}
	}
	t.consumers = alive
	return declares, append([]*consumerSpec(nil), alive...)
}

// restoreAfterReconnect khai báo lại toàn bộ topology rồi mở lại mọi consumer còn sống trên connection mới. Lỗi chỉ
// log: nếu connection lại chết ngay, lần reconnect sau sẽ phát lại lần nữa.
func (r *RabbitMQService) restoreAfterReconnect() {
	r.consumerMu.Lock()
	defer r.consumerMu.Unlock()

	declares, consumers := r.registry.snapshot()
	for _, declare := range declares {
		if err := declare(); err != nil {
			log.Printf("[RabbitMQ] Re-declare topology after reconnect failed: %v", err)
		}
	}
	r.mu.RLock()
	current := r.conn
	r.mu.RUnlock()
	restored := 0
	for _, spec := range consumers {
		if spec.conn == current && current != nil && !current.IsClosed() {
			continue // đã mở trên connection mới (ConsumeMessages chạy ngay sau connect): không mở trùng
		}
		if err := r.startConsumer(spec); err != nil {
			log.Printf("[RabbitMQ] Re-register consumer queue=%s after reconnect failed: %v", spec.queue, err)
			continue
		}
		restored++
	}
	log.Printf("[RabbitMQ] Restored %d topology declaration(s) and %d consumer(s)", len(declares), restored)
}
