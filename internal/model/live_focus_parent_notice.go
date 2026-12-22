package model

import (
	"time"

	"github.com/google/uuid"
)

// LiveFocusParentNotice: dấu "đã báo phụ huynh con kém tập trung" cho một học sinh ở một khối 15 phút của một buổi live.
// Khoá chính (phiên, học sinh, khối) bảo đảm mỗi khối báo tối đa một lần dù job chạy lại mỗi phút hay chạy trên nhiều
// instance; số dòng của một (phiên, học sinh) là số lần đã báo trong buổi, dùng để giới hạn tối đa mỗi buổi.
type LiveFocusParentNotice struct {
	LivestreamSessionID uuid.UUID `gorm:"type:uuid;primaryKey" json:"livestream_session_id"`
	StudentID           uuid.UUID `gorm:"type:uuid;primaryKey" json:"student_id"`
	// BlockIndex: khối thứ mấy tính từ started_at của phiên, khối 1 = phút 0–15.
	BlockIndex  int       `gorm:"primaryKey;autoIncrement:false;check:block_index >= 1" json:"block_index"`
	FocusScore  int       `gorm:"not null" json:"focus_score"`
	ParentCount int       `gorm:"not null;default:0" json:"parent_count"`
	CreatedAt   time.Time `gorm:"autoCreateTime" json:"created_at"`
}

func (LiveFocusParentNotice) TableName() string { return "live_focus_parent_notices" }
