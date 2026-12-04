package model

import (
	"time"

	"github.com/google/uuid"
)

// Trạng thái hồ sơ nhân sự của tổ chức. SSOT cho CHECK của org_staff_profiles.status.
const (
	OrgStaffActive   = "active"
	OrgStaffOnLeave  = "on_leave"
	OrgStaffInactive = "inactive"
)

var OrgStaffStatuses = []string{OrgStaffActive, OrgStaffOnLeave, OrgStaffInactive}

// OrgStaffProfile: hồ sơ nhân sự của MỘT người trong MỘT tổ chức (chức danh, bộ môn, ngày vào, trạng thái). Một người có
// thể làm việc ở nhiều tổ chức nên hồ sơ gắn với cặp (tổ chức, người dùng), không nằm trên users. Hồ sơ là dữ liệu nội bộ
// của tổ chức: người dùng khác tổ chức không đọc được.
type OrgStaffProfile struct {
	ID             uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrganizationID uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uq_org_staff_org_user,priority:1" json:"organization_id"`
	UserID         uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uq_org_staff_org_user,priority:2;index" json:"user_id"`
	Title          *string    `gorm:"type:varchar(150)" json:"title,omitempty"`      // chức danh
	Department     *string    `gorm:"type:varchar(150)" json:"department,omitempty"` // bộ môn
	JoinedAt       *time.Time `gorm:"type:date" json:"joined_at,omitempty"`          // ngày vào
	Status         string     `gorm:"type:varchar(20);not null;default:'active';check:chk_org_staff_profiles_status,status IN ('active','on_leave','inactive')" json:"status"`
	Note           *string    `gorm:"type:text" json:"note,omitempty"`
	CreatedBy      *uuid.UUID `gorm:"type:uuid" json:"created_by,omitempty"`
	CreatedAt      time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt      time.Time  `gorm:"autoUpdateTime" json:"updated_at"`

	Organization *Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
	User         *User         `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
}

func (OrgStaffProfile) TableName() string { return "org_staff_profiles" }
