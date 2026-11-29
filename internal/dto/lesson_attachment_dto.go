package dto

import (
	"time"

	"github.com/google/uuid"
)

// LessonAttachmentDTO (Discord #9): contract app mobile, snake_case. url là presigned GET có hạn tới
// url_expires_at; client hết hạn thì gọi lại GET danh sách, không tự lưu url lâu dài.
type LessonAttachmentDTO struct {
	ID           uuid.UUID `json:"id"`
	FileName     string    `json:"file_name"`
	FileSize     int64     `json:"file_size"`
	MimeType     string    `json:"mime_type"`
	URL          string    `json:"url"`
	URLExpiresAt time.Time `json:"url_expires_at"`
	CreatedAt    time.Time `json:"created_at"`
}
