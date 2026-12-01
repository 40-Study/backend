package service

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// Topic LiveKit data channel của chat livestream. "lk-chat-message" mang tin mới (giữ tên cũ); "lk-chat-event" mang
// thay đổi trên tin đã có (ghim, bỏ ghim, xoá) để client cập nhật mà không gọi lại REST.
const (
	ChatTopicMessage = "lk-chat-message"
	ChatTopicEvent   = "lk-chat-event"

	ChatEventPinned   = "message_pinned"
	ChatEventUnpinned = "message_unpinned"
	ChatEventDeleted  = "message_deleted"
)

const chatBroadcastTimeout = 15 * time.Second

// chatMessagePacket: gói "lk-chat-message" = các trường của ChatMessageResponseDTO (id, session_id, user_id,
// user_name, message, is_pinned, parent_id, created_at) cộng timestamp (ms) mà client cũ đang đọc.
type chatMessagePacket struct {
	dto.ChatMessageResponseDTO
	Timestamp int64 `json:"timestamp"`
}

// chatEventPacket: gói "lk-chat-event". is_pinned là trạng thái ghim sau thao tác; actor_id là người thao tác.
type chatEventPacket struct {
	Type      string    `json:"type"`
	MessageID uuid.UUID `json:"message_id"`
	SessionID uuid.UUID `json:"session_id"`
	IsPinned  bool      `json:"is_pinned"`
	IsDeleted bool      `json:"is_deleted"`
	ActorID   uuid.UUID `json:"actor_id"`
	Timestamp int64     `json:"timestamp"`
}

// broadcastNewMessage phát tin vừa lưu. Đọc lại từ DB để có tên người gửi; đọc lỗi thì vẫn phát với dữ liệu đang có.
func (s *ChatService) broadcastNewMessage(saved *model.ChatMessage) {
	bg, cancel := context.WithTimeout(context.Background(), chatBroadcastTimeout)
	defer cancel()
	msg := saved
	if reloaded, err := s.repo.GetByID(bg, saved.ID); err == nil && reloaded != nil {
		msg = reloaded
	}
	s.sendToSessionRoom(bg, msg.SessionID, ChatTopicMessage, chatMessagePacket{
		ChatMessageResponseDTO: s.toResponseDTO(*msg),
		Timestamp:              msg.CreatedAt.UnixMilli(),
	})
}

// broadcastChatEvent phát (không chặn request) một thay đổi trên tin đã có, sau khi DB đã ghi thành công.
func (s *ChatService) broadcastChatEvent(msg *model.ChatMessage, eventType string, actorID uuid.UUID, isPinned bool) {
	packet := chatEventPacket{
		Type:      eventType,
		MessageID: msg.ID,
		SessionID: msg.SessionID,
		IsPinned:  isPinned,
		IsDeleted: eventType == ChatEventDeleted,
		ActorID:   actorID,
		Timestamp: time.Now().UnixMilli(),
	}
	utils.SafeGo(func() {
		bg, cancel := context.WithTimeout(context.Background(), chatBroadcastTimeout)
		defer cancel()
		s.sendToSessionRoom(bg, msg.SessionID, ChatTopicEvent, packet)
	})
}

// sendToSessionRoom gửi packet vào phòng LiveKit của phiên. Lỗi chỉ ghi log: dữ liệu đã nằm trong DB, client đọc lại
// được qua REST.
func (s *ChatService) sendToSessionRoom(ctx context.Context, sessionID uuid.UUID, topic string, packet any) {
	if s.livestreamRepo == nil || s.livekitSvc == nil {
		return
	}
	session, err := s.livestreamRepo.GetByID(ctx, sessionID)
	if err != nil || session == nil {
		return
	}
	payload, err := json.Marshal(packet)
	if err != nil {
		return
	}
	if err := s.livekitSvc.SendData(ctx, session.RoomName, dto.SendDataDTO{Data: string(payload), Topic: topic}); err != nil {
		log.Printf("[CHAT] phát %s vào phòng %s thất bại: %v", topic, session.RoomName, err)
	}
}
