package database

// org_staff_migration.go — hồ sơ nhân sự, hợp đồng, bảng công của tổ chức. Chỉ TẠO bảng mới (không đụng
// bảng có sẵn, không có cột mới nullable trên bảng cũ nên hành vi cá nhân không đổi). AutoMigrate idempotent: chạy lại khi
// khởi động không làm gì nếu bảng đã đủ. Gọi MỘT lần trong Migrate, sau AutoMigrate chính (cần organizations, users).

import (
	"fmt"

	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

func migrateOrgStaffTables(db *gorm.DB) error {
	if err := db.AutoMigrate(
		&model.OrgStaffProfile{},
		&model.OrgContract{},
	); err != nil {
		return fmt.Errorf("migrate org staff tables: %w", err)
	}
	return nil
}
