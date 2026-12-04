package database

// org_branches_rooms_migration.go — chi nhánh và phòng học của tổ chức (org_branches, org_rooms) cùng hai cột room_id nullable
// trên classes và class_sessions. Bảng và cột do AutoMigrate tạo (model.OrgBranch, model.OrgRoom, Class.RoomID,
// ClassSession.RoomID: cột nullable, FK ON DELETE SET NULL, không viết lại bảng); file này chỉ thêm phần AutoMigrate không
// làm được: unique index MỘT PHẦN (không phân biệt hoa thường, bỏ qua bản ghi xoá mềm) để tên chi nhánh không trùng trong
// tổ chức và tên phòng không trùng trong chi nhánh. Idempotent (IF NOT EXISTS), gọi sau AutoMigrate.

import (
	"fmt"

	"gorm.io/gorm"
)

var orgBranchRoomIndexStatements = []string{
	`CREATE UNIQUE INDEX IF NOT EXISTS uq_org_branches_org_name
		ON org_branches (organization_id, lower(name)) WHERE deleted_at IS NULL`,
	`CREATE UNIQUE INDEX IF NOT EXISTS uq_org_rooms_branch_name
		ON org_rooms (branch_id, lower(name)) WHERE deleted_at IS NULL`,
}

func ensureOrgBranchRoomIndexes(db *gorm.DB) error {
	for _, stmt := range orgBranchRoomIndexStatements {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("org branches/rooms index: %w", err)
		}
	}
	return nil
}
