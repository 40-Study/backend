package service

import (
	"context"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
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
		s.notifier.SendToUser(p.UserID, socket.EventConversationNewMessage, socket.ConversationNewMessagePayload{
			ConversationID:  msg.ConversationID,
			MessageID:       msg.ID,
			SenderID:        msg.SenderID,
			SenderName:      msg.SenderName,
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
