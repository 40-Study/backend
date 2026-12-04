package database

// org_branch_migration.go — GD1 B1d: chi nhánh/phòng của tổ chức. AutoMigrate tạo bảng org_branches, org_rooms và cột
// nullable classes.room_id, class_sessions.room_id (+ index thường). Ở đây chỉ thêm partial unique index tên (không phân biệt
// hoa thường, bỏ dòng đã xoá mềm) mà AutoMigrate không tạo được. Bảng mới nên tạo index thường (không CONCURRENTLY). Idempotent.

import (
	"fmt"

	"gorm.io/gorm"
)

const (
	orgBranchNameUniqueIndex = "idx_org_branches_org_name_live"
	orgRoomNameUniqueIndex   = "idx_org_rooms_branch_name_live"
)

func ensureOrgBranchIndexes(db *gorm.DB) error {
	stmts := []string{
		"CREATE UNIQUE INDEX IF NOT EXISTS " + orgBranchNameUniqueIndex +
			" ON org_branches (organization_id, lower(name)) WHERE deleted_at IS NULL",
		"CREATE UNIQUE INDEX IF NOT EXISTS " + orgRoomNameUniqueIndex +
			" ON org_rooms (branch_id, lower(name)) WHERE deleted_at IS NULL",
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			return fmt.Errorf("org branch/room index: %w", err)
		}
	}
	return nil
}
