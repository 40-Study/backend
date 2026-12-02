package queue

import (
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

// SetupDelayQueue khai báo queue giữ message đúng `delay` rồi dead-letter về deadLetterKey của cùng exchange.
// TTL đặt ở mức queue (không phải từng message) để message hết hạn theo đúng thứ tự vào, không bị message
// có TTL dài chặn ở đầu hàng. Exchange phải đã được SetupQueue khai báo.
func (r *RabbitMQService) SetupDelayQueue(exchange, queue, routingKey, deadLetterKey string, delay time.Duration) error {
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
