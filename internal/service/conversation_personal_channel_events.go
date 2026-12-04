package service

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/socket"
)

// conversationPreviewRunes: độ dài tối đa (ký tự) của preview trong EventConversationNewMessage.
const conversationPreviewRunes = 100

// publishNewMessageToParticipants phát EventConversationNewMessage tới kênh cá nhân (user:<id>) của mọi thành viên
// còn trong hội thoại trừ người gửi. Bổ sung cho gói đầy đủ ở conversation:<id>: client chưa đăng ký kênh hội thoại
// (chưa mở hội thoại, hội thoại mới) vẫn biết có tin mới. Lỗi đọc thành viên chỉ log: tin đã lưu và đã phát ở kênh
// hội thoại, sự kiện phụ này không được làm hỏng việc gửi.
func (s *ConversationService) publishNewMessageToParticipants(ctx context.Context, senderID uuid.UUID, msg dto.MessageResponse) {
	recipients, err := s.participantRepo.ListActiveRecipients(ctx, msg.ConversationID, senderID)
	if err != nil {
		log.Printf("[conversation] không đọc được thành viên hội thoại %s để phát tin mới lên kênh cá nhân: %v", msg.ConversationID, err)
		return
	}
	preview := ""
	if msg.Content != nil {
		if preview = truncateRunes(*msg.Content, conversationPreviewRunes); preview != *msg.Content {
			preview += "…"
		}
	}
	for _, p := range recipients {
		s.recordNewMessageNotice(p, msg, preview)
		s.notifier.SendToUser(p.UserID, socket.EventConversationNewMessage, socket.ConversationNewMessagePayload{
			ConversationID:  msg.ConversationID,
			MessageID:       msg.ID,
			SenderID:        msg.SenderID,
			SenderName:      msg.SenderName,
			SenderFullName:  msg.SenderFullName,
			Type:            msg.Type,
			Preview:         preview,
			AttachmentCount: len(msg.Attachments),
			IsMuted:         p.IsMuted,
			CreatedAt:       msg.CreatedAt,
		})
	}
}

// publishConversationCreated phát EventConversationCreated tới kênh cá nhân của các thành viên trừ người tạo.
func (s *ConversationService) publishConversationCreated(conv *model.Conversation, creatorID uuid.UUID) {
	payload := socket.ConversationCreatedPayload{
		ConversationID: conv.ID,
		Type:           string(conv.Type),
		CreatedBy:      creatorID,
		CreatedAt:      time.Now().UTC(),
	}
	for _, p := range conv.Participants {
		if p.UserID == creatorID {
			continue
		}
		s.notifier.SendToUser(p.UserID, socket.EventConversationCreated, payload)
	}
}

// recordNewMessageNotice ghi thông báo new_message (gộp theo hội thoại) cho người nhận KHÔNG online và không tắt tiếng hội thoại.
// Trước đây tin nhắn chỉ có sự kiện realtime nên người đang tắt app không thấy gì trong danh sách thông báo (Discord bug-report).
// Người đang online đã nhận conversation_new_message nên không ghi thêm. Lỗi chỉ log: tin đã gửi xong.
func (s *ConversationService) recordNewMessageNotice(p repository.ParticipantRecipient, msg dto.MessageResponse, preview string) {
	if s.messageNotices == nil || p.IsMuted || (s.notifier != nil && s.notifier.IsUserOnline(p.UserID)) {
		return
	}
	sender := msg.SenderName
	if msg.SenderFullName != nil && *msg.SenderFullName != "" {
		sender = *msg.SenderFullName
	}
	content := preview
	if content == "" && len(msg.Attachments) > 0 {
		content = "Đã gửi tệp đính kèm"
	}
	if content == "" {
		content = "Bạn có tin nhắn mới"
	}
	data, err := json.Marshal(map[string]any{
		"conversation_id": msg.ConversationID,
		"message_id":      msg.ID,
		"sender_id":       msg.SenderID,
		"sender_name":     sender,
	})
	if err != nil {
		return
	}
	title := "Tin nhắn mới từ " + sender
	if err := s.messageNotices.UpsertConversationMessageNotice(p.UserID, msg.ConversationID, title, content, data); err != nil {
		log.Printf("[conversation] không ghi được thông báo tin nhắn mới cho %s: %v", p.UserID, err)
		return
	}
	// Người nhận đang offline nên không có sự kiện WebSocket: chỉ đẩy push ra thiết bị (nếu có FCM).
	refType, convID := "conversation", msg.ConversationID
	s.notifier.PushOnly(p.UserID, socket.NotificationPayload{Title: title, Content: content,
		NotificationType: model.NotificationTypeNewMessage, ReferenceType: &refType, ReferenceID: &convID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339), Data: data})
}
