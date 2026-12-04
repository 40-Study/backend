package database

// audit_log_org_migration.go — GD0 B0c: nhật ký hoạt động theo tổ chức. audit_logs là bảng chỉ-thêm, lớn dần và được ghi
// trên mọi thao tác quản trị, nên:
//   - TRƯỚC AutoMigrate (migrateAuditLogOrganizationColumn): thêm cột organization_id (uuid, nullable, không default: chỉ
//     sửa catalog, không viết lại bảng) với lock_timeout để không xếp hàng chặn mọi INSERT nhật ký sau một giao dịch dài.
//     Đã có cột hoặc bảng chưa có (DB mới, AutoMigrate tạo cả bảng) thì không làm gì.
//   - SAU AutoMigrate (ensureAuditLogOrgIndex): CREATE INDEX CONCURRENTLY (organization_id, created_at DESC), chạy NGOÀI
//     giao dịch (mỗi câu một Exec). Lần tạo concurrently trước bị ngắt để lại index INVALID thì DROP CONCURRENTLY rồi tạo lại.
// Không điền lại dòng cũ. Idempotent.

import (
	"fmt"

	"gorm.io/gorm"
)

const (
	auditLogOrgIndex = "idx_audit_logs_org_created"
	// auditLogAddColumnLockTimeout: chờ khoá ACCESS EXCLUSIVE tối đa chừng này; quá thì khởi động lỗi rõ ràng (chạy lại sau).
	auditLogAddColumnLockTimeout = "5s"
)

func migrateAuditLogOrganizationColumn(db *gorm.DB) error {
	if !db.Migrator().HasTable("audit_logs") || db.Migrator().HasColumn("audit_logs", "organization_id") {
		return nil
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL lock_timeout = '" + auditLogAddColumnLockTimeout + "'").Error; err != nil {
			return err
		}
		return tx.Exec("ALTER TABLE audit_logs ADD COLUMN IF NOT EXISTS organization_id uuid").Error
	})
	if err != nil {
		return fmt.Errorf("add audit_logs.organization_id: %w", err)
	}
	return nil
}

// auditLogOrgIndexStateSQL: trạng thái index trong schema hiện tại; không có dòng nào = chưa có index.
const auditLogOrgIndexStateSQL = `
	SELECT i.indisvalid
	FROM pg_index i
	JOIN pg_class c ON c.oid = i.indexrelid
	JOIN pg_namespace n ON n.oid = c.relnamespace
	WHERE c.relname = ? AND n.nspname = current_schema()`

func ensureAuditLogOrgIndex(db *gorm.DB) error {
	var valid []bool
	if err := db.Raw(auditLogOrgIndexStateSQL, auditLogOrgIndex).Scan(&valid).Error; err != nil {
		return fmt.Errorf("check %s: %w", auditLogOrgIndex, err)
	}
	if len(valid) == 1 && valid[0] {
		return nil
	}
	if len(valid) == 1 {
		if err := db.Exec("DROP INDEX CONCURRENTLY IF EXISTS " + auditLogOrgIndex).Error; err != nil {
			return fmt.Errorf("drop invalid %s: %w", auditLogOrgIndex, err)
		}
	}
	if err := db.Exec("CREATE INDEX CONCURRENTLY IF NOT EXISTS " + auditLogOrgIndex +
		" ON audit_logs (organization_id, created_at DESC)").Error; err != nil {
		return fmt.Errorf("create %s: %w", auditLogOrgIndex, err)
	}
	return nil
}
