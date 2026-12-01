package dto

import (
	"time"

	"github.com/google/uuid"
)

// ============================================================================
// CONVERSATION DTOs
// ============================================================================

type CreateDirectConversationRequest struct {
	UserID uuid.UUID `json:"user_id" validate:"required"`
}

type ConversationBrief struct {
	ID uuid.UUID `json:"id"`
}

type ConversationResponse struct {
	ID            uuid.UUID        `json:"id"`
	Type          string           `json:"type"`
	Name          *string          `json:"name,omitempty"`
	GroupID       *uuid.UUID       `json:"group_id,omitempty"`
	LastMessage   *MessageResponse `json:"last_message,omitempty"`
	LastMessageAt *time.Time       `json:"last_message_at,omitempty"`
	MessageCount  int64            `json:"message_count"`
	UnreadCount   int              `json:"unread_count"`
	IsMuted       bool             `json:"is_muted"`
	IsPinned      bool             `json:"is_pinned"`
	// IsBlocked chỉ có ở GET /conversations/:id và POST /conversations/direct của DM 1-1: true khi giữa hai người có
	// chặn ở BẤT KỲ chiều nào (web khoá ô nhập ngay khi mở). Con trỏ + omitempty để danh sách và chat nhóm không trả
	// một "false" không được tính. Chỉ là cờ, cố ý KHÔNG nói ai chặn ai.
	IsBlocked    *bool                 `json:"is_blocked,omitempty"`
	Participants []ParticipantResponse `json:"participants,omitempty"`
	CreatedAt    time.Time             `json:"created_at"`
	UpdatedAt    time.Time             `json:"updated_at"`
}

type ConversationListResponse struct {
	Conversations []ConversationResponse `json:"conversations"`
	TotalCount    int64                  `json:"total_count"`
	Page          int                    `json:"page"`
	Limit         int                    `json:"limit"`
}

type ParticipantResponse struct {
	UserID   uuid.UUID `json:"user_id"`
	UserName string    `json:"user_name"`
	// FullName là họ tên hiển thị (QA hồi quy A-12): web ưu tiên hơn user_name như bong bóng tin nhắn; vắng mặt khi
	// chưa có họ tên để web rơi về user_name.
	FullName   *string    `json:"full_name,omitempty"`
	AvatarURL  *string    `json:"avatar_url,omitempty"`
	IsOnline   bool       `json:"is_online"`
	JoinedAt   time.Time  `json:"joined_at"`
	LastReadAt *time.Time `json:"last_read_at,omitempty"`
}

// ============================================================================
// MESSAGE DTOs
// ============================================================================

type SendMessageRequest struct {
	Content   *string     `json:"content,omitempty" validate:"required_without=Attachments"`
	Type      string      `json:"type" validate:"omitempty,oneof=TEXT IMAGE FILE VIDEO AUDIO STICKER COIN_GIFT SHARED_LESSON SHARED_COURSE POLL"`
	ReplyToID *uuid.UUID  `json:"reply_to_id,omitempty"`
	Metadata  interface{} `json:"metadata,omitempty"`
	// Attachments: upload_id (POST /api/attachments/upload) của CHÍNH người gửi, chưa gắn tin nào; tối đa
	// MaxMessageAttachments. Gắn trong cùng transaction với tin.
	Attachments []uuid.UUID `json:"attachments,omitempty" validate:"omitempty,max=10"`
}

// MaxMessageAttachments: số tệp tối đa trong một tin.
const MaxMessageAttachments = 10

// MessageUploadResponse: kết quả POST /api/attachments/upload. upload_id dùng trong SendMessageRequest.attachments.
type MessageUploadResponse struct {
	UploadID  uuid.UUID `json:"upload_id"`
	FileName  string    `json:"file_name"`
	MimeType  string    `json:"mime_type"`
	FileSize  int64     `json:"file_size"`
	CreatedAt time.Time `json:"created_at"`
}

type EditMessageRequest struct {
	Content string `json:"content" validate:"required,min=1"`
}

type MessageResponse struct {
	ID             uuid.UUID  `json:"id"`
	ConversationID uuid.UUID  `json:"conversation_id"`
	SenderID       *uuid.UUID `json:"sender_id,omitempty"`
	SenderName     string     `json:"sender_name"`
	// SenderFullName là họ tên hiển thị của người gửi (web ưu tiên hơn sender_name = user_name, đồng nhất với danh
	// sách thành viên nhóm); bỏ trống khi người gửi chưa có họ tên.
	SenderFullName *string                     `json:"sender_full_name,omitempty"`
	SenderAvatar   *string                     `json:"sender_avatar,omitempty"`
	Type           string                      `json:"type"`
	Content        *string                     `json:"content,omitempty"`
	Metadata       interface{}                 `json:"metadata,omitempty"`
	ReplyTo        *MessageReplyResponse       `json:"reply_to,omitempty"`
	Status         string                      `json:"status"`
	IsEdited       bool                        `json:"is_edited"`
	EditedAt       *time.Time                  `json:"edited_at,omitempty"`
	IsPinned       bool                        `json:"is_pinned"`
	Reactions      []MessageReactionResponse   `json:"reactions,omitempty"`
	Attachments    []MessageAttachmentResponse `json:"attachments,omitempty"`
	CreatedAt      time.Time                   `json:"created_at"`
}

type MessageReplyResponse struct {
	ID         uuid.UUID  `json:"id"`
	SenderID   *uuid.UUID `json:"sender_id,omitempty"`
	SenderName string     `json:"sender_name"`
	// SenderFullName: như MessageResponse.SenderFullName, cho dòng "trả lời ...".
	SenderFullName *string `json:"sender_full_name,omitempty"`
	Content        *string `json:"content,omitempty"`
	Type           string  `json:"type"`
}

type MessageListResponse struct {
	Messages   []MessageResponse `json:"messages"`
	TotalCount int64             `json:"total_count"`
	Page       int               `json:"page"`
	Limit      int               `json:"limit"`
}

type MessageReactionResponse struct {
	Emoji string      `json:"emoji"`
	Count int         `json:"count"`
	Users []uuid.UUID `json:"users"`
}

type MessageAttachmentResponse struct {
	ID       uuid.UUID `json:"id"`
	FileName string    `json:"file_name"`
	// FileURL: presigned GET ngắn hạn (xem URLExpiresAt); hết hạn thì đọc lại tin để lấy link mới.
	FileURL      string     `json:"file_url"`
	URLExpiresAt *time.Time `json:"url_expires_at,omitempty"`
	FileSize     *int64     `json:"file_size,omitempty"`
	MimeType     *string    `json:"mime_type,omitempty"`
	ThumbnailURL *string    `json:"thumbnail_url,omitempty"`
}

type AddReactionRequest struct {
	Emoji string `json:"emoji" validate:"required,min=1,max=20"`
}

type UnreadCountResponse struct {
	TotalUnread   int                       `json:"total_unread"`
	Conversations []ConversationUnreadCount `json:"conversations"`
}

type ConversationUnreadCount struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	UnreadCount    int       `json:"unread_count"`
}

type SearchMessagesRequest struct {
	Query          string     `json:"query" validate:"required,min=1"`
	ConversationID *uuid.UUID `json:"conversation_id,omitempty"`
}
