package database

// absence_request_requester_migration.go — học sinh tự xin phép vắng. absence_requests có thêm người gửi
// (requester_user_id, requester_role) và parent_user_id thành nullable (đơn học sinh tự gửi không có phụ huynh).
//
// DB dùng chung với backend bản cũ, nên chỉ THÊM cột và NỚI ràng buộc, không đổi/xoá gì của dữ liệu cũ:
//   - TRƯỚC AutoMigrate (migrateAbsenceRequestRequesterColumns): parent_user_id DROP NOT NULL; thêm requester_user_id
//     (nullable: bản cũ INSERT không có cột này) và requester_role NOT NULL DEFAULT 'PARENT' (dòng cũ và dòng bản cũ ghi
//     đều là phụ huynh gửi). Đã áp dụng thì bỏ qua, không ALTER bảng mỗi lần khởi động.
//   - SAU AutoMigrate (runAbsenceRequestRequesterBackfill): điền requester_user_id = parent_user_id cho dòng còn thiếu
//     (dòng cũ + dòng bản cũ vừa ghi), và CHECK "có ít nhất một người gửi" (chỉ thêm khi chưa có).
//
// Bản cũ chạy lại AutoMigrate trên DB này không siết lại NOT NULL (GORM chỉ nới, không siết cột đã có) và đọc
// parent_user_id NULL thành uuid rỗng, nên không làm hỏng khởi động của bản cũ.

import (
	"fmt"

	"gorm.io/gorm"
)

const absenceRequestRequesterColumnsSQL = `
	ALTER TABLE absence_requests ALTER COLUMN parent_user_id DROP NOT NULL;
	ALTER TABLE absence_requests ADD COLUMN IF NOT EXISTS requester_user_id uuid;
	ALTER TABLE absence_requests ADD COLUMN IF NOT EXISTS requester_role varchar(20) NOT NULL DEFAULT 'PARENT';
`

// absenceRequesterReadySQL: 1 khi parent_user_id đã nullable và hai cột người gửi đã có (đã áp dụng).
const absenceRequesterReadySQL = `
	SELECT (
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'absence_requests'
		  AND column_name = 'parent_user_id' AND is_nullable = 'YES'
	) + (
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'absence_requests'
		  AND column_name IN ('requester_user_id', 'requester_role')
	)`

// migrateAbsenceRequestRequesterColumns chạy TRƯỚC AutoMigrate. Bảng chưa có (DB mới) hoặc đã áp dụng thì không làm gì.
func migrateAbsenceRequestRequesterColumns(db *gorm.DB) error {
	if !db.Migrator().HasTable("absence_requests") {
		return nil
	}
	var ready int64
	if err := db.Raw(absenceRequesterReadySQL).Scan(&ready).Error; err != nil {
		return fmt.Errorf("check absence_requests requester columns: %w", err)
	}
	if ready == 3 {
		return nil
	}
	if err := db.Exec(absenceRequestRequesterColumnsSQL).Error; err != nil {
		return fmt.Errorf("add absence_requests requester columns: %w", err)
	}
	return nil
}

const absenceRequesterBackfillSQL = `
	UPDATE absence_requests SET requester_user_id = parent_user_id
	WHERE requester_user_id IS NULL AND parent_user_id IS NOT NULL`

const absenceRequesterCheckSQL = `
DO $$
BEGIN
	IF NOT EXISTS (
		SELECT 1 FROM pg_constraint c JOIN pg_class t ON t.oid = c.conrelid
		WHERE c.conname = 'chk_absence_requests_has_requester' AND t.relname = 'absence_requests'
		  AND t.relnamespace = current_schema()::regnamespace
	) THEN
		ALTER TABLE absence_requests ADD CONSTRAINT chk_absence_requests_has_requester
			CHECK (parent_user_id IS NOT NULL OR requester_user_id IS NOT NULL);
	END IF;
END $$;`

// runAbsenceRequestRequesterBackfill gọi từ RunPostMigrations. UPDATE chỉ chạm dòng còn thiếu người gửi (thường là không
// dòng nào), CHECK chỉ thêm khi chưa có.
func runAbsenceRequestRequesterBackfill(db *gorm.DB) error {
	if err := db.Exec(absenceRequesterBackfillSQL).Error; err != nil {
		return fmt.Errorf("backfill absence_requests.requester_user_id: %w", err)
	}
	if err := db.Exec(absenceRequesterCheckSQL).Error; err != nil {
		return fmt.Errorf("post-migration %q failed: %w", "chk_absence_requests_has_requester", err)
	}
	return nil
}
