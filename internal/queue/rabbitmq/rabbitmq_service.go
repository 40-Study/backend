package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"study.com/v1/internal/config"
	"study.com/v1/internal/utils"
)

/*
RabbitMQService

Thiết kế theo pattern:

Application
    ↓
RabbitMQService (Wrapper)
    ↓
Connection (TCP)
    ↓
Channel (AMQP session)
    ↓
Exchange → Queue → Consumer

Lý do tách connect(), handleReconnect():
- Connection có thể chết bất ngờ (network drop, broker restart)
- Khi chết phải reconnect + tạo lại channel
- Nếu không, publish/consume sẽ fail âm thầm
*/

type RabbitMQServiceInterface interface {
	SetupQueue(exchange, queue, routingKey string) error
	PublishMessage(ctx context.Context, exchange, routingKey string, message interface{}) error
	ConsumeMessages(ctx context.Context, queue string, handler func(context.Context, []byte) error) error
	Close() error
}

type RabbitMQService struct {
	conn *amqp.Connection
	// channel publish dùng chung. Sau khi khởi tạo không bao giờ nil (VideoQueueSetup gọi thẳng method trên nó): lúc
	// đang đổi connection/mở lại, nó là channel cũ đã đóng và lệnh trên nó trả amqp.ErrClosed.
	channel *amqp.Channel
	// connNotify: channel báo đóng của conn hiện tại, để nhánh recover theo dõi lại đúng connection đang sống.
	connNotify chan *amqp.Error

	url string

	mu sync.RWMutex // bảo vệ channel/connection/isClosing khi reconnect

	isClosing bool

	// Topology (exchange/queue/bind) và consumer đã đăng ký, phát lại trên mỗi connection mới: queue/consumer gắn với
	// connection cũ chết cùng nó, nếu không đăng ký lại thì sau reconnect không ai nhận message. Xem
	// rabbitmq_topology_registry.go.
	registry topologyRegistry
	// consumerMu tuần tự hoá ConsumeMessages với restoreAfterReconnect (xem ConsumeMessages).
	consumerMu sync.Mutex

	// Chờ giữa các lần reconnect thất bại: bắt đầu reconnectBaseDelay, nhân đôi tới reconnectMaxDelay.
	reconnectBaseDelay time.Duration
	reconnectMaxDelay  time.Duration
}

const (
	defaultReconnectBaseDelay = time.Second
	defaultReconnectMaxDelay  = 30 * time.Second
)

var errServiceClosing = errors.New("rabbitmq service is closing")

//
// =======================
// Constructor
// =======================
//

// connect mở connection mới và trả channel báo đóng CỦA RIÊNG connection này. amqp091 đóng channel báo đóng khi
// connection đóng, nên không được dùng lại cho connection sau: gắn channel đã đóng vào connection mới làm thư viện
// close/send vào channel đã đóng ở lần đóng kế tiếp -> panic, sập cả API.
//
// connect KHÔNG mở channel publish: người gọi khai báo lại topology trước (restoreAfterReconnect) rồi mới
// openPublishChannel, để publish sau reconnect không rơi vào exchange chưa có (404 giết channel). Trong khoảng đó
// r.channel vẫn là channel cũ đã đóng nên PublishMessage trả amqp.ErrClosed.
func (r *RabbitMQService) connect() (chan *amqp.Error, error) {

	var conn *amqp.Connection
	var err error

	// retry 5 lần
	for i := range 5 {
		i++
		conn, err = amqp.Dial(r.url)
		if err == nil {
			break
		}
		log.Printf("[RabbitMQ] Connect failed, retrying %d...", i)
		time.Sleep(2 * time.Second)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to connect: %w", err)
	}

	// Đăng ký TRƯỚC khi công bố connection: buffer 1 để thư viện gửi lỗi đóng không bị chặn dù handleReconnect
	// chưa kịp nhận.
	notifyClose := conn.NotifyClose(make(chan *amqp.Error, 1))

	r.mu.Lock()
	if r.isClosing {
		// Close() chạy trong lúc đang reconnect: không công bố connection mới, đóng nó luôn.
		r.mu.Unlock()
		conn.Close()
		return nil, errServiceClosing
	}
	r.conn = conn
	r.connNotify = notifyClose
	r.mu.Unlock()

	log.Println("[RabbitMQ] Connected successfully")

	return notifyClose, nil
}

func buildAMQPURL(cfg *config.Config) string {

	scheme := "amqp"

	username := url.QueryEscape(cfg.RabbitMQUser)
	password := url.QueryEscape(cfg.RabbitMQPassword)

	vhost := cfg.RabbitMQVHost
	if vhost == "" {
		vhost = "/"
	}

	return fmt.Sprintf(
		"%s://%s:%s@%s:%s/%s",
		scheme,
		username,
		password,
		cfg.RabbitMQHost,
		cfg.RabbitMQPort,
		vhost,
	)
}

func NewRabbitMQService(cfg *config.Config) (*RabbitMQService, error) {

	r := &RabbitMQService{
		url:                buildAMQPURL(cfg),
		reconnectBaseDelay: defaultReconnectBaseDelay,
		reconnectMaxDelay:  defaultReconnectMaxDelay,
	}

	notifyClose, err := r.connect()
	if err != nil {
		return nil, err
	}
	if err := r.openPublishChannel(); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("open publish channel: %w", err)
	}

	r.watchConnection(notifyClose, false)

	return r, nil
}

func (r *RabbitMQService) closing() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.isClosing
}

// watchConnection chạy handleReconnect trong goroutine có recover: lỗi MQ không được làm chết process API. resume =
// true thì trước đó khai báo lại topology, mở lại consumer và channel publish trên connection hiện tại.
//
// Nếu vòng panic (vd trong restoreAfterReconnect, ngay sau khi đã kết nối lại), recover KHÔNG mở connection thứ hai
// chồng lên connection đang sống (connection đó sẽ không ai theo dõi, consumer trên nó chết lặng lẽ khi nó đứt):
// connection còn mở thì theo dõi lại chính nó, đã đóng mới kết nối lại; cả hai đường đều chạy lại bước khôi phục.
func (r *RabbitMQService) watchConnection(notifyClose chan *amqp.Error, resume bool) {
	go func() {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("[RabbitMQ] recovered panic in reconnect loop: %v", p)
				// Chờ một nhịp để panic lặp lại (cùng nguyên nhân) không thành vòng quay dồn dập.
				time.Sleep(r.reconnectBaseDelay)
				if next := r.connectionToWatchAfterPanic(); next != nil {
					r.watchConnection(next, true)
				}
			}
		}()
		if resume {
			r.resumeAfterConnect()
		}
		r.handleReconnect(notifyClose)
	}()
}

// connectionToWatchAfterPanic trả channel báo đóng của connection hiện tại nếu nó còn mở, không thì kết nối lại.
// Trả nil khi service đang đóng.
func (r *RabbitMQService) connectionToWatchAfterPanic() chan *amqp.Error {
	r.mu.RLock()
	conn, notify, closing := r.conn, r.connNotify, r.isClosing
	r.mu.RUnlock()
	if closing {
		return nil
	}
	if conn != nil && !conn.IsClosed() && notify != nil {
		return notify
	}
	return r.reconnectWithBackoff()
}

// resumeAfterConnect: khai báo lại topology + mở lại consumer TRƯỚC, rồi mới mở channel publish.
func (r *RabbitMQService) resumeAfterConnect() {
	r.restoreAfterReconnect()
	if err := r.openPublishChannel(); err != nil {
		log.Printf("[RabbitMQ] Open publish channel after reconnect failed: %v", err)
	}
}

// handleReconnect chờ connection hiện tại đóng rồi kết nối lại. Mỗi connection có channel báo đóng riêng (xem
// connect). Channel bị đóng mà không có lỗi (ok == false: đóng êm, hoặc broker cắt sau khi đã gửi lỗi) cũng là mất
// kết nối.
func (r *RabbitMQService) handleReconnect(notifyClose chan *amqp.Error) {
	for {
		amqpErr, ok := <-notifyClose

		if r.closing() {
			log.Println("[RabbitMQ] Closed intentionally")
			return
		}

		if ok {
			log.Printf("[RabbitMQ] Connection lost: %v", amqpErr)
		} else {
			log.Println("[RabbitMQ] Connection closed without error, reconnecting")
		}

		notifyClose = r.reconnectWithBackoff()
		if notifyClose == nil {
			log.Println("[RabbitMQ] Closed intentionally")
			return
		}
		log.Println("[RabbitMQ] Reconnected successfully")
		r.resumeAfterConnect()
	}
}

// reconnectWithBackoff thử connect tới khi được, chờ tăng dần (base, 2x, 4x... tối đa max) giữa các lần để không
// quay vòng dồn dập khi broker sập lâu. Trả nil khi service đang đóng.
func (r *RabbitMQService) reconnectWithBackoff() chan *amqp.Error {
	delay := r.reconnectBaseDelay
	for {
		if r.closing() {
			return nil
		}
		time.Sleep(delay)
		if r.closing() {
			return nil
		}

		notifyClose, err := r.connect()
		if err == nil {
			return notifyClose
		}
		if errors.Is(err, errServiceClosing) {
			return nil
		}
		log.Printf("[RabbitMQ] Reconnect failed, retrying in %s: %v", delay, err)
		delay *= 2
		if delay > r.reconnectMaxDelay {
			delay = r.reconnectMaxDelay
		}
	}
}

//
// =======================
// getChannel()
// =======================
//
// Trả về channel thread-safe
// Vì reconnect có thể thay đổi channel pointer
//

func (r *RabbitMQService) getChannel() *amqp.Channel {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.channel
}

// openPublishChannel mở channel publish dùng chung trên connection hiện tại và theo dõi nó. Lỗi cấp channel (vd
// publish vào exchange không tồn tại -> 404) đóng riêng channel này trong khi connection vẫn sống; không theo dõi
// thì mọi PublishMessage sau đó trả amqp.ErrClosed tới lần đứt connection kế tiếp.
func (r *RabbitMQService) openPublishChannel() error {
	r.mu.RLock()
	conn := r.conn
	r.mu.RUnlock()
	if conn == nil || conn.IsClosed() {
		return fmt.Errorf("connection not ready")
	}
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	// Buffer 1: thư viện gửi lỗi đóng không bị chặn kể cả khi Close() đang giữ mu.
	chClosed := ch.NotifyClose(make(chan *amqp.Error, 1))

	r.mu.Lock()
	if r.isClosing || r.conn != conn {
		// Đang đóng, hoặc connection đã bị thay trong lúc mở: channel này không còn là của ai.
		r.mu.Unlock()
		_ = ch.Close()
		return nil
	}
	old := r.channel
	r.channel = ch
	r.mu.Unlock()
	if old != nil && old != ch {
		_ = old.Close()
	}

	go r.watchPublishChannel(conn, ch, chClosed)
	return nil
}

// watchPublishChannel chờ channel publish đóng; nếu connection vẫn là connection hiện tại và còn mở (lỗi chỉ ở cấp
// channel) thì mở lại channel publish. Connection đứt thì handleReconnect lo, Close() thì thôi.
func (r *RabbitMQService) watchPublishChannel(conn *amqp.Connection, ch *amqp.Channel, chClosed chan *amqp.Error) {
	amqpErr := <-chClosed
	delay := r.reconnectBaseDelay
	for {
		r.mu.RLock()
		// r.channel != ch: đã có channel mới thay (resumeAfterConnect hoặc lượt mở lại khác), không mở thêm.
		stop := r.isClosing || r.conn != conn || r.channel != ch
		r.mu.RUnlock()
		if stop || conn.IsClosed() {
			return
		}
		if amqpErr != nil {
			log.Printf("[RabbitMQ] Publish channel closed (%v), reopening", amqpErr)
			amqpErr = nil
		}
		err := r.openPublishChannel()
		if err == nil {
			return
		}
		log.Printf("[RabbitMQ] Reopen publish channel failed, retrying in %s: %v", delay, err)
		time.Sleep(delay)
		delay = min(delay*2, r.reconnectMaxDelay)
	}
}

// openChannel mở một channel RIÊNG trên connection hiện tại.
//
// Vì sao không dùng channel chung cho lệnh đồng bộ (declare, bind, qos, consume)? amqp091-go không khoá cặp
// "gửi yêu cầu, chờ trả lời" của một channel (Channel.call): hai goroutine cùng gọi lệnh đồng bộ trên CÙNG
// channel có thể nhận nhầm trả lời của nhau và nhận ErrCommandInvalid — Exception (503) "unexpected command
// received". Lúc khởi động app.go chạy SetupQueue trên goroutine chính trong khi worker gọi ConsumeMessages
// trên goroutine khác, nên mỗi lệnh đồng bộ phải có channel của riêng nó. Publish vẫn dùng channel chung
// (Publish tự khoá channel và không chờ trả lời).
func (r *RabbitMQService) openChannel() (*amqp.Channel, error) {
	r.mu.RLock()
	conn := r.conn
	r.mu.RUnlock()
	if conn == nil || conn.IsClosed() {
		return nil, fmt.Errorf("connection not ready")
	}
	return conn.Channel()
}

//
// =======================
// SetupQueue()
// =======================
//
// Khai báo Exchange + Queue + Bind
//
// Tại sao cần?
// - RabbitMQ không tự tạo exchange nếu chưa tồn tại
// - Sau reconnect phải declare lại topology
//

func (r *RabbitMQService) SetupQueue(
	exchange string,
	queue string,
	routingKey string,
) error {
	return r.registry.rememberTopology("queue|"+exchange+"|"+queue+"|"+routingKey, func() error {
		return r.declareQueue(exchange, queue, routingKey)
	})
}

// declareQueue khai báo exchange + queue + bind trên connection hiện tại (gọi lần đầu và khi phát lại sau reconnect).
func (r *RabbitMQService) declareQueue(exchange, queue, routingKey string) error {

	// Channel riêng, đóng khi xong: xem openChannel.
	ch, err := r.openChannel()
	if err != nil {
		return fmt.Errorf("open setup channel: %w", err)
	}
	defer ch.Close()

	// Declare exchange
	if err := ch.ExchangeDeclare(
		exchange, // tên exchange
		"direct", // loại exchange
		true,     // durable: restart broker không mất exchange
		false,    // autoDelete: false vì muốn exchange tồn tại lâu dài
		false,    // internal: false vì producer/consumer có thể publish/consume trực tiếp
		false,    // noWait: false vì muốn chờ RabbitMQ confirm đã declare xong
		nil,      // args
	); err != nil {
		return err
	}

	// Declare queue
	_, err = ch.QueueDeclare(
		queue,
		true,
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		return err
	}

	// Bind queue với exchange
	return ch.QueueBind(
		queue,
		routingKey,
		exchange,
		false,
		nil,
	)
}

//
// =======================
// PublishMessage()
// =======================
//
// Gửi message vào exchange
// Dùng PublishWithContext để có timeout/cancel
//

func (r *RabbitMQService) PublishMessage(
	ctx context.Context,
	exchange string,
	routingKey string,
	message interface{},
) error {

	body, err := json.Marshal(message)
	if err != nil {
		return err
	}

	ch := r.getChannel()
	if ch == nil {
		return fmt.Errorf("channel not ready")
	}

	return ch.PublishWithContext(
		ctx,
		exchange,
		routingKey,
		false,
		false,
		amqp.Publishing{
			ContentType:  "application/json",
			Body:         body,
			DeliveryMode: amqp.Persistent, // message không mất khi restart
			Timestamp:    time.Now(),
		},
	)
}

//
// =======================
// ConsumeMessages()
// =======================
//
// Manual ACK pattern:
// - Thành công → Ack
// - Lỗi → Nack + requeue
//

func (r *RabbitMQService) ConsumeMessages(
	ctx context.Context,
	queue string,
	handler func(context.Context, []byte) error,
) error {
	// consumerMu khoá chung với restoreAfterReconnect: đăng ký + mở consumer là một bước, nên lần phát lại sau reconnect
	// không thể chạy giữa chừng (bỏ sót consumer vừa mở trên connection cũ, hoặc mở trùng consumer vừa mở trên
	// connection mới).
	r.consumerMu.Lock()
	defer r.consumerMu.Unlock()

	spec := &consumerSpec{ctx: ctx, queue: queue, handler: handler}
	r.registry.rememberConsumer(spec)
	if err := r.startConsumer(spec); err != nil {
		r.registry.forgetConsumer(spec)
		return err
	}
	return nil
}

// startConsumer mở channel + Consume cho spec trên connection hiện tại. Khi connection chết, msgs đóng và goroutine
// thoát; restoreAfterReconnect gọi lại hàm này trên connection mới.
// Gọi khi đang giữ consumerMu. Ghi spec.conn = connection consumer đang chạy trên đó.
func (r *RabbitMQService) startConsumer(spec *consumerSpec) error {
	ctx, queue, handler := spec.ctx, spec.queue, spec.handler
	if ctx.Err() != nil {
		// Consumer đã bị huỷ: không mở lại (tránh xử lý thêm một message sau khi huỷ).
		return nil
	}

	r.mu.RLock()
	conn := r.conn
	r.mu.RUnlock()
	if conn == nil || conn.IsClosed() {
		return fmt.Errorf("open consumer channel: connection not ready")
	}
	// Mỗi consumer một channel riêng (xem openChannel); Qos cũng vì thế áp dụng đúng cho riêng consumer này.
	ch, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open consumer channel: %w", err)
	}

	// Giới hạn xử lý 1 message mỗi lần
	if err := ch.Qos(1, 0, false); err != nil {
		ch.Close()
		return err
	}

	msgs, err := ch.Consume(
		queue,
		"",
		false, // manual ack
		false, // exclusive: false vì có thể có nhiều consumer
		false, // noLocal: false vì consumer có thể nhận message do chính nó publish
		false, // noWait: false vì muốn chờ RabbitMQ confirm đã setup xong consumer
		nil,
	)
	if err != nil {
		ch.Close()
		return err
	}
	spec.conn = conn

	// M-05 (audit 260909 vòng 2): bọc SafeGo — panic trong handler(ctx, d.Body) của 1 message
	// (business logic tuỳ consumer) trước đây sập cả process, kéo theo mọi queue/worker khác
	// đang chạy chung. Sau recover, riêng consumer loop này dừng — vẫn tốt hơn sập cả server.
	utils.SafeGo(func() {
		defer ch.Close()
		for {
			select {
			case <-ctx.Done():
				return

			case d, ok := <-msgs:
				if !ok {
					return
				}

				err := handler(ctx, d.Body)
				if err != nil {
					if nackErr := d.Nack(false, true); nackErr != nil { // retry
						log.Printf("[RabbitMQ] Nack queue=%s failed: %v", queue, nackErr)
					}
				} else if ackErr := d.Ack(false); ackErr != nil {
					log.Printf("[RabbitMQ] Ack queue=%s failed: %v", queue, ackErr)
				}
			}
		}
	})

	return nil
}

//
// =======================
// Close()
// =======================
//
// Đóng connection gracefully
//

func (r *RabbitMQService) Close() error {

	r.mu.Lock()
	defer r.mu.Unlock()

	r.isClosing = true

	if r.channel != nil {
		r.channel.Close()
	}

	if r.conn != nil {
		return r.conn.Close()
	}

	return nil
}
