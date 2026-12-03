package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// SetupDelayQueue khai báo queue giữ message đúng `delay` rồi dead-letter về deadLetterKey của cùng exchange.
// TTL đặt ở mức queue (không phải từng message) để message hết hạn theo đúng thứ tự vào, không bị message
// có TTL dài chặn ở đầu hàng. Exchange phải đã được SetupQueue khai báo.
func (r *RabbitMQService) SetupDelayQueue(exchange, queue, routingKey, deadLetterKey string, delay time.Duration) error {
	key := fmt.Sprintf("delay|%s|%s|%s|%s|%s", exchange, queue, routingKey, deadLetterKey, delay)
	return r.registry.rememberTopology(key, func() error {
		return r.declareDelayQueue(exchange, queue, routingKey, deadLetterKey, delay)
	})
}

func (r *RabbitMQService) declareDelayQueue(exchange, queue, routingKey, deadLetterKey string, delay time.Duration) error {
	ch, err := r.openChannel()
	if err != nil {
		return fmt.Errorf("open delay queue channel: %w", err)
	}
	defer ch.Close()

	if _, err := ch.QueueDeclare(queue, true, false, false, false, amqp.Table{
		"x-message-ttl":             int64(delay / time.Millisecond),
		"x-dead-letter-exchange":    exchange,
		"x-dead-letter-routing-key": deadLetterKey,
	}); err != nil {
		return err
	}
	return ch.QueueBind(queue, routingKey, exchange, false, nil)
}

// PublishConfirmed publish message persistent với publisher confirm + mandatory, trên channel riêng dùng một lần (confirm
// mode theo channel, không đụng channel publish chung). Chỉ trả nil khi broker đã nhận VÀ route được vào ít nhất một
// queue — dùng cho publish mà sau đó message gốc bị Ack nên mất bản này là mất lời mời.
func (r *RabbitMQService) PublishConfirmed(ctx context.Context, exchange, routingKey string, message interface{}) error {
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	ch, err := r.openChannel()
	if err != nil {
		return fmt.Errorf("open publish channel: %w", err)
	}
	defer ch.Close()
	if err := ch.Confirm(false); err != nil {
		return fmt.Errorf("enable publisher confirms: %w", err)
	}
	returns := ch.NotifyReturn(make(chan amqp.Return, 1))

	conf, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, routingKey, true, false, amqp.Publishing{
		ContentType:  "application/json",
		Body:         body,
		DeliveryMode: amqp.Persistent,
		Timestamp:    time.Now(),
	})
	if err != nil {
		return err
	}
	acked, err := conf.WaitContext(ctx)
	if err != nil {
		return fmt.Errorf("wait publish confirm: %w", err)
	}
	// basic.return được giao trước basic.ack của cùng message trên cùng channel.
	select {
	case ret := <-returns:
		return fmt.Errorf("message unroutable (%s/%s): %d %s", exchange, routingKey, ret.ReplyCode, ret.ReplyText)
	default:
	}
	if !acked {
		return fmt.Errorf("broker nacked message (%s/%s)", exchange, routingKey)
	}
	return nil
}
