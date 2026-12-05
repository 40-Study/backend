package model

import "github.com/google/uuid"

// org_branch.go (GD1 B1d, ORG-1.6): chi nhánh và phòng học của tổ chức. Lớp (classes.room_id) và buổi học
// (class_sessions.room_id) gắn phòng bằng cột uuid không FK; phòng của buổi = room_id của buổi, không có thì phòng của lớp.
//
// Tên chi nhánh duy nhất trong tổ chức, tên phòng duy nhất trong chi nhánh (không phân biệt hoa thường, chỉ tính dòng chưa
// xoá mềm): partial unique index tạo sau AutoMigrate (database/org_branch_migration.go).

// Trạng thái chi nhánh / phòng. Phòng hoặc chi nhánh "inactive" vẫn hiện trong danh sách nhưng không gắn mới vào lớp/buổi.
const (
	OrgBranchStatusActive   = "active"
	OrgBranchStatusInactive = "inactive"
)

type OrgBranch struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;index" json:"organization_id"`
	Name           string    `gorm:"type:varchar(255);not null" json:"name"`
	Address        *string   `gorm:"type:varchar(500)" json:"address,omitempty"`
	Status         string    `gorm:"type:varchar(20);not null;default:'active';check:chk_org_branches_status,status IN ('active','inactive')" json:"status"`
}

func (OrgBranch) TableName() string { return "org_branches" }

type OrgRoom struct {
	BaseModel
	OrganizationID uuid.UUID `gorm:"type:uuid;not null;index" json:"organization_id"`
	BranchID       uuid.UUID `gorm:"type:uuid;not null;index" json:"branch_id"`
	Name           string    `gorm:"type:varchar(255);not null" json:"name"`
	Capacity       *int      `gorm:"check:chk_org_rooms_capacity,capacity IS NULL OR capacity > 0" json:"capacity,omitempty"`
	Status         string    `gorm:"type:varchar(20);not null;default:'active';check:chk_org_rooms_status,status IN ('active','inactive')" json:"status"`
}

func (OrgRoom) TableName() string { return "org_rooms" }
