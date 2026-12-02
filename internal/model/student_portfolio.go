package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// StudentPortfolio lưu bản CV / Portfolio do học viên tạo cùng trợ lý AI từ dữ liệu học trên 40Study.
// Mỗi học viên có một hồ sơ chính (unique user_id) để chỉnh sửa, xuất PDF hoặc tái sinh nhiều lần.
type StudentPortfolio struct {
	ID        uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	UserID    uuid.UUID      `gorm:"type:uuid;uniqueIndex;not null" json:"user_id"`
	Document  datatypes.JSON `gorm:"type:jsonb;not null" json:"document"`

	User User `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
}

func (StudentPortfolio) TableName() string { return "student_portfolios" }
