package model

import (
	"time"

	"github.com/google/uuid"
)

// Vai trò của một lượt trong ai_chat_turns.
const (
	AIChatRoleUser      = "user"
	AIChatRoleAssistant = "assistant"
)

// AIChatTurn là một lượt hội thoại với trợ lý AI (câu hỏi của người dùng hoặc câu trả lời cuối của AI), do SERVER ghi sau
// mỗi lượt. Dùng để nạp lại cuộc trò chuyện cho harness khi checkpoint của nó trống (khởi động lại, đường dự phòng).
// Chỉ lưu chữ: không có kết quả tool, id nội bộ hay token. SessionID là id gốc của client, luôn đi kèm UserID.
type AIChatTurn struct {
	ID        int64     `gorm:"primaryKey;autoIncrement" json:"-"`
	UserID    uuid.UUID `gorm:"type:uuid;not null;index:idx_ai_chat_turns_session,priority:1" json:"-"`
	SessionID string    `gorm:"type:varchar(100);not null;index:idx_ai_chat_turns_session,priority:2" json:"-"`
	Role      string    `gorm:"type:varchar(16);not null;check:role IN ('user','assistant')" json:"-"`
	Content   string    `gorm:"type:text;not null" json:"-"`
	CreatedAt time.Time `json:"-"`
}
