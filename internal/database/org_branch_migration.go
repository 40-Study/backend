package database

// org_branch_migration.go — GD1 B1d: chi nhánh/phòng của tổ chức. AutoMigrate tạo bảng org_branches, org_rooms và cột
// nullable classes.room_id, class_sessions.room_id. Ở đây thêm partial unique index tên (không phân biệt hoa thường, bỏ dòng
// đã xoá mềm) — bảng mới nên tạo index thường — và index room_id trên classes/class_sessions (bảng lớn, đang chạy) bằng
// CREATE INDEX CONCURRENTLY ngoài transaction như audit_log_org_migration.go (index INVALID do lần trước hỏng: xoá rồi tạo lại).
// Idempotent.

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
	if err := ensureIndexConcurrently(db, classRoomIndex, "classes (room_id)"); err != nil {
		return err
	}
	return ensureIndexConcurrently(db, sessionRoomIndex, "class_sessions (room_id)")
}

const (
	classRoomIndex   = "idx_classes_room_id"
	sessionRoomIndex = "idx_class_sessions_room_id"
)

// ensureIndexConcurrently: tạo index (không khoá ghi bảng) nếu chưa có; index INVALID thì xoá CONCURRENTLY rồi tạo lại.
func ensureIndexConcurrently(db *gorm.DB, name, on string) error {
	var valid []bool
	if err := db.Raw(auditLogOrgIndexStateSQL, name).Scan(&valid).Error; err != nil {
		return fmt.Errorf("check %s: %w", name, err)
	}
	if len(valid) == 1 && valid[0] {
		return nil
	}
	if len(valid) == 1 {
		if err := db.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + name).Error; err != nil {
			return fmt.Errorf("drop invalid %s: %w", name, err)
		}
	}
	if err := db.Exec("CREATE INDEX CONCURRENTLY IF NOT EXISTS " + name + " ON " + on).Error; err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	return nil
}
