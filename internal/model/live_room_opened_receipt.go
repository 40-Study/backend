package model

import (
	"time"

	"github.com/google/uuid"
)

// LiveRoomOpenedReceipt: dấu "đã báo phòng đã mở" cho một người của một phiên live (buổi học theo lịch). Thông báo có
// thể bị người dùng xoá hẳn (notifications không có deleted_at); dấu này giữ lại để job không gửi lại, nên mỗi người
// nhận tối đa một lần cho mỗi phòng. Nhắc "bắt đầu sau 15 phút" cũng chỉ bỏ cho người đã có dấu này.
type LiveRoomOpenedReceipt struct {
	LivestreamSessionID uuid.UUID `gorm:"type:uuid;primaryKey" json:"livestream_session_id"`
	UserID              uuid.UUID `gorm:"type:uuid;primaryKey" json:"user_id"`
	CreatedAt           time.Time `gorm:"autoCreateTime" json:"created_at"`
}

func (LiveRoomOpenedReceipt) TableName() string { return "live_room_opened_receipts" }
