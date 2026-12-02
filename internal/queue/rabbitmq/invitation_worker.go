package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// ===================== Constants =====================

const (
	InvitationExchange   = "invitation"
	InvitationSendQueue  = "invitation.send"
	InvitationSendKey    = "invitation.send"
	InvitationEventQueue = "invitation.event"
	InvitationEventKey   = "invitation.event"
)

// ===================== Messages =====================

// InvitationSendMessage — đẩy vào queue khi tạo lời mời, worker sẽ gửi email + noti
type InvitationSendMessage struct {
	InvitationID uuid.UUID `json:"invitation_id"`
	StudentID    uuid.UUID `json:"student_id"`
	StudentName  string    `json:"student_name"`
	InviteeEmail string    `json:"invitee_email"`
	Relationship string    `json:"relationship"`
	Token        string    `json:"token"`
	Message      *string   `json:"message,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// InvitationEventMessage — đẩy vào queue khi phụ huynh accept/reject, worker gửi noti cho student
type InvitationEventMessage struct {
	InvitationID uuid.UUID `json:"invitation_id"`
	StudentID    uuid.UUID `json:"student_id"`
	ParentName   string    `json:"parent_name"`
	ParentEmail  string    `json:"parent_email"`
	Action       string    `json:"action"` // accepted, rejected
	CreatedAt    time.Time `json:"created_at"`
}

// ===================== Queue Setup =====================

// SetupInvitationQueues khai báo exchange + queue cho invitation worker
func SetupInvitationQueues(svc *RabbitMQService) error {
	if svc == nil {
		return fmt.Errorf("RabbitMQ not available")
	}

	if err := svc.SetupQueue(InvitationExchange, InvitationSendQueue, InvitationSendKey); err != nil {
		return fmt.Errorf("setup invitation send queue: %w", err)
	}
	if err := svc.SetupQueue(InvitationExchange, InvitationEventQueue, InvitationEventKey); err != nil {
		return fmt.Errorf("setup invitation event queue: %w", err)
	}

	for _, delay := range invitationRetryDelays() {
		key := invitationRetryKey(delay)
		if err := svc.SetupDelayQueue(InvitationExchange, key, key, InvitationSendKey, delay); err != nil {
			return fmt.Errorf("setup invitation retry queue %s: %w", key, err)
		}
	}

	log.Println("[RabbitMQ] Invitation queues setup successfully")
	return nil
}

// ===================== Notifier Interface =====================

// InvitationNotifier gửi notification qua WebSocket + lưu DB
type InvitationNotifier interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

// ===================== Worker =====================

// InvitationWorker consume messages từ RabbitMQ và xử lý: gửi email, bắn noti
type InvitationWorker struct {
	rabbitMQ  *RabbitMQService
	cfg       *config.Config
	notifier  InvitationNotifier
	sender    InvitationEmailSender
	store     InvitationEmailStore
	publisher invitationPublisher
}

func NewInvitationWorker(
	rabbitMQ *RabbitMQService,
	cfg *config.Config,
	notifier InvitationNotifier,
) *InvitationWorker {
	w := &InvitationWorker{
		rabbitMQ: rabbitMQ,
		cfg:      cfg,
		notifier: notifier,
		sender:   smtpInvitationSender{cfg: cfg},
	}
	if rabbitMQ != nil { // tránh interface khác nil bọc con trỏ nil
		w.publisher = rabbitMQ
	}
	return w
}

// WithEmailStore gắn nơi lưu trạng thái gửi email; bắt buộc để worker gửi email lời mời.
func (w *InvitationWorker) WithEmailStore(store InvitationEmailStore) *InvitationWorker {
	w.store = store
	return w
}

// Start khởi chạy 2 consumer: send invitation + handle event
func (w *InvitationWorker) Start(ctx context.Context) error {
	// Consumer 1: gửi email lời mời
	if err := w.rabbitMQ.ConsumeMessages(ctx, InvitationSendQueue, w.handleSendInvitation); err != nil {
		return fmt.Errorf("start invitation send consumer: %w", err)
	}
	log.Println("[InvitationWorker] Send consumer started")

	// Consumer 2: xử lý event accept/reject
	if err := w.rabbitMQ.ConsumeMessages(ctx, InvitationEventQueue, w.handleInvitationEvent); err != nil {
		return fmt.Errorf("start invitation event consumer: %w", err)
	}
	log.Println("[InvitationWorker] Event consumer started")

	return nil
}

// storeErrorPause: nghỉ trước khi trả lỗi DB lên consumer (Nack + requeue ngay) để DB sập không gây vòng lặp nóng.
var storeErrorPause = 5 * time.Second

// handleSendInvitation — gửi email cho phụ huynh + noti cho student.
// Lỗi tạm thời được lên lịch gửi lại có backoff, lỗi vĩnh viễn hoặc hết số lần thử thì đánh dấu hỏng; cả hai trường
// hợp đều Ack message (không bao giờ Nack+requeue vì lỗi gửi, nếu không sẽ lặp liên tục và chạm giới hạn đăng nhập SMTP).
func (w *InvitationWorker) handleSendInvitation(ctx context.Context, data []byte) error {
	var msg InvitationSendMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		log.Printf("[InvitationWorker] Failed to unmarshal send message: %v", err)
		return nil // Không retry message hỏng format
	}
	if w.store == nil {
		log.Printf("[InvitationWorker] email store chưa được gắn, bỏ invitation=%s", msg.InvitationID)
		return nil
	}

	// Tên miền dành riêng/địa chỉ sai không cần cả lượt xác thực SMTP: đánh dấu hỏng ngay.
	if permanent := w.permanentRecipientError(msg.InviteeEmail); permanent != nil {
		log.Printf("[InvitationWorker] Not sending email to %s: %v", msg.InviteeEmail, permanent)
		return w.failInvitation(ctx, msg.InvitationID, permanent)
	}

	attempts, claimed, err := w.store.BeginEmailAttempt(ctx, msg.InvitationID)
	if err != nil {
		log.Printf("[InvitationWorker] BeginEmailAttempt invitation=%s: %v", msg.InvitationID, err)
		time.Sleep(storeErrorPause)
		return err
	}
	if !claimed {
		log.Printf("[InvitationWorker] Bỏ qua invitation=%s: đã gửi/đã hỏng/không còn hiệu lực", msg.InvitationID)
		return nil
	}

	log.Printf("[InvitationWorker] Processing invitation: student=%s email=%s attempt=%d/%d", msg.StudentName, msg.InviteeEmail, attempts, invitationMaxEmailAttempts)

	sendErr := w.sender.SendInvitation(msg.InviteeEmail, msg.StudentName, msg.Relationship, msg.Token)
	if sendErr != nil {
		log.Printf("[InvitationWorker] FAILED send email to %s (attempt %d/%d): %v", msg.InviteeEmail, attempts, invitationMaxEmailAttempts, sendErr)
		switch {
		case utils.IsPermanentEmailError(sendErr):
			return w.failInvitation(ctx, msg.InvitationID, sendErr)
		case attempts >= invitationMaxEmailAttempts:
			return w.failInvitation(ctx, msg.InvitationID, fmt.Errorf("gave up after %d attempts: %w", attempts, sendErr))
		}
		return w.scheduleRetry(ctx, msg, attempts, sendErr)
	}
	log.Printf("[InvitationWorker] Email sent to %s", msg.InviteeEmail)

	if err := w.store.MarkEmailSent(ctx, msg.InvitationID); err != nil {
		// Email đã đi: không được Nack (sẽ gửi trùng). Trạng thái sent không ghi được chỉ làm số liệu lệch.
		log.Printf("[InvitationWorker] MarkEmailSent invitation=%s: %v", msg.InvitationID, err)
	}

	// 2. Tạo notification cho student: "Đã gửi lời mời thành công"
	refType := "parent_invitation"
	w.notify(dto.CreateNotificationDTO{
		UserIDs:          []uuid.UUID{msg.StudentID},
		Title:            "Lời mời phụ huynh đã được gửi",
		Content:          fmt.Sprintf("Email mời %s (%s) đã được gửi tới %s", msg.Relationship, msg.InviteeEmail, msg.InviteeEmail),
		NotificationType: model.NotificationTypeParentInvitationSent,
		ReferenceType:    &refType,
		ReferenceID:      &msg.InvitationID,
	})

	log.Printf("[InvitationWorker] Done: invitation=%s", msg.InvitationID)
	return nil
}

func (w *InvitationWorker) permanentRecipientError(email string) error {
	switch {
	case !utils.IsValidEmail(email):
		return utils.ErrInvalidEmailAddress
	case utils.IsReservedEmailDomain(email):
		return utils.ErrReservedEmailDomain
	}
	return nil
}

// failInvitation đánh dấu email lời mời hỏng vĩnh viễn rồi Ack message.
func (w *InvitationWorker) failInvitation(ctx context.Context, id uuid.UUID, reason error) error {
	if err := w.store.MarkEmailFailed(ctx, id, reason.Error()); err != nil {
		log.Printf("[InvitationWorker] MarkEmailFailed invitation=%s: %v", id, err)
		time.Sleep(storeErrorPause)
		return err
	}
	log.Printf("[InvitationWorker] Email failed permanently: invitation=%s reason=%v", id, reason)
	return nil
}

// scheduleRetry ghi lần thử kế tiếp vào DB rồi đẩy message vào delay queue tương ứng.
func (w *InvitationWorker) scheduleRetry(ctx context.Context, msg InvitationSendMessage, attempts int, sendErr error) error {
	delay := invitationRetryDelay(attempts)
	if err := w.store.ScheduleEmailRetry(ctx, msg.InvitationID, sendErr.Error(), time.Now().Add(delay)); err != nil {
		log.Printf("[InvitationWorker] ScheduleEmailRetry invitation=%s: %v", msg.InvitationID, err)
	}
	if w.publisher == nil {
		return w.failInvitation(ctx, msg.InvitationID, fmt.Errorf("no queue to schedule retry: %w", sendErr))
	}
	if err := w.publisher.PublishMessage(ctx, InvitationExchange, invitationRetryKey(delay), msg); err != nil {
		log.Printf("[InvitationWorker] publish retry invitation=%s: %v", msg.InvitationID, err)
		return w.failInvitation(ctx, msg.InvitationID, fmt.Errorf("could not schedule retry (%v): %w", err, sendErr))
	}
	log.Printf("[InvitationWorker] Retry scheduled: invitation=%s attempt=%d next in %v", msg.InvitationID, attempts+1, delay)
	return nil
}

// handleInvitationEvent — phụ huynh accept/reject → noti cho student
func (w *InvitationWorker) handleInvitationEvent(ctx context.Context, data []byte) error {
	var msg InvitationEventMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		log.Printf("[InvitationWorker] Failed to unmarshal event message: %v", err)
		return nil
	}

	log.Printf("[InvitationWorker] Processing event: action=%s parent=%s student=%s", msg.Action, msg.ParentEmail, msg.StudentID)

	refType := "parent_invitation"

	switch msg.Action {
	case "accepted":
		// Noti cho student
		w.notify(dto.CreateNotificationDTO{
			UserIDs:          []uuid.UUID{msg.StudentID},
			Title:            "Phụ huynh đã chấp nhận lời mời!",
			Content:          fmt.Sprintf("%s (%s) đã chấp nhận làm phụ huynh của bạn.", msg.ParentName, msg.ParentEmail),
			NotificationType: model.NotificationTypeParentInvitationAccepted,
			ReferenceType:    &refType,
			ReferenceID:      &msg.InvitationID,
		})

		// Gửi email xác nhận cho student (optional)
		// utils.SendEmail(w.cfg, ...)

	case "rejected":
		w.notify(dto.CreateNotificationDTO{
			UserIDs:          []uuid.UUID{msg.StudentID},
			Title:            "Phụ huynh đã từ chối lời mời",
			Content:          fmt.Sprintf("%s đã từ chối lời mời phụ huynh.", msg.ParentEmail),
			NotificationType: model.NotificationTypeParentInvitationRejected,
			ReferenceType:    &refType,
			ReferenceID:      &msg.InvitationID,
		})
	}

	log.Printf("[InvitationWorker] Event processed: %s for invitation=%s", msg.Action, msg.InvitationID)
	return nil
}

// notify (Discord #4): trước đây lỗi của SendNotification bị bỏ qua nên thông báo không lưu được (CHECK
// constraint từ chối type) mà không ai biết. Chỉ log, KHÔNG trả lỗi lên consumer: ConsumeMessages Nack+requeue
// không giới hạn số lần, nên trả lỗi ở đây sẽ (1) gửi lại email mời mỗi lần requeue và (2) lặp vô hạn khi lỗi
// là cố định (vd constraint).
func (w *InvitationWorker) notify(req dto.CreateNotificationDTO) {
	if w.notifier == nil {
		log.Printf("[InvitationWorker] notifier nil, bỏ thông báo %s", req.NotificationType)
		return
	}
	if err := w.notifier.SendNotification(req); err != nil {
		log.Printf("[InvitationWorker] FAILED save notification type=%s users=%v: %v", req.NotificationType, req.UserIDs, err)
	}
}
