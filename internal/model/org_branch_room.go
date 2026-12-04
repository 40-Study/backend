package model

import "github.com/google/uuid"

// OrgBranch: chi nhánh của một tổ chức (cơ sở học). Xoá mềm (BaseModel.DeletedAt). Tên không trùng trong tổ chức
// (không phân biệt hoa thường, bỏ qua bản ghi đã xoá: unique index một phần ở database/org_branches_rooms_migration.go).
type OrgBranch struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;index" json:"organization_id"`
	Name           string    `gorm:"type:varchar(255);not null" json:"name"`
	Address        *string   `gorm:"type:varchar(500)" json:"address,omitempty"`
	IsActive       bool      `gorm:"not null;default:true" json:"is_active"`

	Organization Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
	Rooms        []OrgRoom    `gorm:"foreignKey:BranchID" json:"-"`
}

func (OrgBranch) TableName() string { return "org_branches" }

// OrgRoom: phòng học thuộc một chi nhánh. organization_id lặp lại từ chi nhánh để mọi truy vấn theo tổ chức (lớp, buổi
// học, lịch tổng) không phải nối bảng; service giữ hai giá trị luôn khớp (phòng luôn cùng tổ chức với chi nhánh).
type OrgRoom struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;index" json:"organization_id"`
	BranchID       uuid.UUID `gorm:"type:uuid;not null;index" json:"branch_id"`
	Name           string    `gorm:"type:varchar(255);not null" json:"name"`
	Capacity       *int      `gorm:"check:capacity IS NULL OR capacity > 0" json:"capacity,omitempty"`
	IsActive       bool      `gorm:"not null;default:true" json:"is_active"`

	Organization Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
	Branch       OrgBranch    `gorm:"foreignKey:BranchID;constraint:OnDelete:CASCADE" json:"-"`
}

func (OrgRoom) TableName() string { return "org_rooms" }
