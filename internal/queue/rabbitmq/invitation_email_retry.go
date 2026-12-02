package queue

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/utils"
)

// Chính sách gửi lại email lời mời: lỗi tạm thời (SMTP 4xx, mạng) được thử lại sau
// invitationRetryBaseDelay * 2^(lần thử-1), tối đa invitationRetryMaxDelay, tới invitationMaxEmailAttempts lần thử
// thì đánh dấu hỏng. Độ trễ do RabbitMQ giữ (queue delay), không chiếm consumer và còn nguyên khi restart.
const (
	invitationMaxEmailAttempts = 6
	invitationRetryBaseDelay   = time.Minute
	invitationRetryMaxDelay    = 10 * time.Minute

	// invitationEmailLease: thời gian một lần claim giữ lời mời (xem BeginEmailAttempt). Phải NHỎ HƠN
	// invitationRetryBaseDelay, nếu không bản retry đầu tiên tới khi hợp đồng thuê còn hiệu lực và bị bỏ nhầm.
	invitationEmailLease = 45 * time.Second
)

// invitationRetryDelay trả độ chờ trước lần thử kế tiếp, sau khi lần thử thứ `attempt` (>=1) thất bại.
func invitationRetryDelay(attempt int) time.Duration {
	delay := invitationRetryBaseDelay
	for i := 1; i < attempt && delay < invitationRetryMaxDelay; i++ {
		delay *= 2
	}
	return min(delay, invitationRetryMaxDelay)
}

func invitationRetryKey(delay time.Duration) string {
	return fmt.Sprintf("%s.retry.%ds", InvitationSendKey, int(delay.Seconds()))
}

// invitationRetryDelays: các độ chờ khác nhau cần một delay queue riêng (mỗi queue một TTL cố định).
func invitationRetryDelays() []time.Duration {
	var delays []time.Duration
	seen := map[time.Duration]bool{}
	for attempt := 1; attempt < invitationMaxEmailAttempts; attempt++ {
		if d := invitationRetryDelay(attempt); !seen[d] {
			seen[d] = true
			delays = append(delays, d)
		}
	}
	return delays
}

// InvitationEmailSender gửi email lời mời; tách khỏi SMTP để test không chạm mạng.
type InvitationEmailSender interface {
	SendInvitation(to, studentName, relationship, token string) error
}

type smtpInvitationSender struct{ cfg *config.Config }

func (s smtpInvitationSender) SendInvitation(to, studentName, relationship, token string) error {
	return utils.SendInvitationEmail(s.cfg, to, studentName, relationship, token)
}

// InvitationEmailStore lưu trạng thái gửi email của từng lời mời (ParentInvitationRepository thoả mãn).
type InvitationEmailStore interface {
	BeginEmailAttempt(ctx context.Context, id uuid.UUID, lease time.Duration) (attempts int, claimed bool, err error)
	MarkEmailSent(ctx context.Context, id uuid.UUID) error
	ScheduleEmailRetry(ctx context.Context, id uuid.UUID, reason string, delay time.Duration) error
	ReleaseEmailLease(ctx context.Context, id uuid.UUID, reason string) error
	MarkEmailFailed(ctx context.Context, id uuid.UUID, reason string) error
}

// invitationPublisher là phần của RabbitMQService mà worker dùng để đẩy message gửi lại. Phải là publish có xác nhận:
// message gốc chỉ được Ack sau khi broker đã nhận và route được bản gửi lại.
type invitationPublisher interface {
	PublishConfirmed(ctx context.Context, exchange, routingKey string, message interface{}) error
}
