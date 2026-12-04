package model

import (
	"time"

	"github.com/google/uuid"
)

type RolePermission struct {
	RoleID       uuid.UUID `gorm:"type:uuid;primaryKey" json:"role_id"`
	PermissionID uuid.UUID `gorm:"type:uuid;primaryKey;index:idx_permission_id" json:"permission_id"`
	CreatedAt    time.Time `gorm:"autoCreateTime" json:"created_at"`

	// Relationships
	Role       Role       `gorm:"foreignKey:RoleID;constraint:OnDelete:CASCADE" json:"role,omitempty"`
	Permission Permission `gorm:"foreignKey:PermissionID;constraint:OnDelete:CASCADE" json:"permission,omitempty"`
}

func (RolePermission) TableName() string {
	return "role_permissions"
}

// Kind của OrgRolePermissionSeed.
const (
	// OrgRoleSeedKindDefault: quyền trong bộ mặc định của vai mặc định đã được cấp (hoặc vai đã có sẵn).
	OrgRoleSeedKindDefault = "default"
	// OrgRoleSeedKindCompat: quyền được cấp ở bước tương thích ORG_MEMBERS_MANAGE.
	OrgRoleSeedKindCompat = "compat"
	// OrgRoleSeedKindCompatExempt: vai tạo/sửa quyền bằng bản sau GD0, bước tương thích bỏ qua quyền này (chưa cấp gì).
	OrgRoleSeedKindCompatExempt = "compat_exempt"
	// OrgRoleSeedKindDefaultRole: dấu mức VAI (PermissionName = OrgRoleSeedRoleMarker): vai này do backfill tạo ra nên được
	// nhận bộ quyền mặc định. Vai cùng tên có sẵn từ trước (tự tạo, đổi tên, tạo lại) không có dấu này nên không được cấp.
	OrgRoleSeedKindDefaultRole = "default_role"
	// OrgRoleSeedRoleMarker: PermissionName của dấu mức vai (không phải tên quyền).
	OrgRoleSeedRoleMarker = "*"
)

// OrgRolePermissionSeed ghi nhớ cặp (org role, tên quyền) mà backfill ĐÃ xử lý (cùng ý tưởng SystemRolePermissionSeed): cặp
// đã có dấu mà không còn dòng role_permissions = người quản trị đã chủ động gỡ, backfill không cấp lại. Khoá theo TÊN quyền
// (không theo id) để đánh dấu được cả khi quyền chưa được seed vào bảng permissions. Không khai báo FK: xoá cứng role để lại
// dấu mồ côi vô hại (id không dùng lại).
type OrgRolePermissionSeed struct {
	RoleID         uuid.UUID `gorm:"type:uuid;primaryKey" json:"role_id"`
	PermissionName string    `gorm:"type:varchar(100);primaryKey" json:"permission_name"`
	Kind           string    `gorm:"type:varchar(20);not null;default:'default'" json:"kind"`
	CreatedAt      time.Time `gorm:"autoCreateTime" json:"created_at"`
}

func (OrgRolePermissionSeed) TableName() string {
	return "org_role_permission_seeds"
}
