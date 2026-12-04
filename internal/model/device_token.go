package model

import (
	"time"

	"github.com/google/uuid"
)

// Nền tảng của thiết bị nhận push (FCM).
const (
	DevicePlatformAndroid = "android"
	DevicePlatformIOS     = "ios"
	DevicePlatformWeb     = "web"
)

// DeviceToken là registration token FCM của một thiết bị/trình duyệt đã đăng nhập. Mỗi token chỉ thuộc một người:
// đăng nhập tài khoản khác trên cùng máy thì token chuyển sang người đó (upsert theo token). Không soft delete:
// token đã huỷ hoặc FCM báo hỏng thì xoá hẳn.
type DeviceToken struct {
	ID         uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	UserID     uuid.UUID `gorm:"type:uuid;not null;index" json:"user_id"`
	Token      string    `gorm:"type:text;not null;uniqueIndex" json:"-"`
	Platform   string    `gorm:"type:varchar(16);not null" json:"platform"`
	LastSeenAt time.Time `gorm:"not null" json:"last_seen_at"`
	CreatedAt  time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt  time.Time `gorm:"autoUpdateTime" json:"updated_at"`

	User User `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
}

func (DeviceToken) TableName() string {
	return "device_tokens"
}

// IsValidDevicePlatform: chỉ nhận android, ios, web.
func IsValidDevicePlatform(p string) bool {
	return p == DevicePlatformAndroid || p == DevicePlatformIOS || p == DevicePlatformWeb
}
