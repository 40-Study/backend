package model

import (
	"time"

	"github.com/google/uuid"
)

// MessageUpload: tệp người dùng tải lên trước khi gửi tin (POST /api/attachments/upload). Chưa gắn tin nào thì chỉ người
// tải lên dùng được (gửi kèm qua SendMessageRequest.attachments); gắn xong thì AttachedAt/MessageID có giá trị và dòng
// message_attachments tương ứng được tạo trong CÙNG transaction. Dòng chưa gắn quá hạn bị job dọn xoá cả object lẫn dòng.
//
// ObjectDeletedAt: object đã bị xoá khỏi kho (người tải lên gỡ tệp chưa gửi, hoặc tin/hội thoại chứa tệp đã bị xoá) nhưng
// dòng còn giữ tới khi ra khỏi cửa sổ hạn mức 24 giờ, để tổng byte tải lên trong 24 giờ vẫn tính tệp đó.
//
// ObjectKey là key trong bucket private (MINIO_BUCKET_NAME), không phải URL: tải về chỉ qua presigned URL ngắn hạn.
type MessageUpload struct {
	ID         uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt  time.Time  `gorm:"index" json:"created_at"`
	UploaderID uuid.UUID  `gorm:"type:uuid;not null;index" json:"uploader_id"`
	ObjectKey  string     `gorm:"type:text;not null" json:"-"`
	FileName   string     `gorm:"type:varchar(255);not null" json:"file_name"`
	MimeType   string     `gorm:"type:varchar(100);not null" json:"mime_type"`
	FileSize   int64      `gorm:"not null" json:"file_size"`
	AttachedAt *time.Time `gorm:"index" json:"attached_at,omitempty"`
	MessageID  *uuid.UUID `gorm:"type:uuid;index" json:"message_id,omitempty"`
	// ObjectDeletedAt: xem chú thích kiểu ở trên.
	ObjectDeletedAt *time.Time `gorm:"index" json:"-"`

	Uploader User `gorm:"foreignKey:UploaderID;constraint:OnDelete:CASCADE" json:"-"`
}

func (MessageUpload) TableName() string {
	return "message_uploads"
}
