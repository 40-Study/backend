package database

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// buildGrowOnlyCheckConstraintSQL: như buildCheckConstraintSQL nhưng CHỈ MỞ RỘNG, không bao giờ thu hẹp. Dùng cho CHECK loại
// thông báo: trên DB dùng chung, các bản backend chạy song song (rolling deploy / nhánh khác nhau) mỗi bản có danh sách
// riêng; bản thu hẹp sẽ làm bản kia không ghi được loại thông báo của nó. Thừa giá trị ở đây vô hại (chỉ là nhãn).
//   - Constraint đã chứa MỌI giá trị yêu cầu (kể cả có thêm giá trị khác) -> để nguyên, không khoá bảng.
//   - Thiếu -> DROP + ADD với HỢP của giá trị đang có trong constraint và giá trị yêu cầu (NOT VALID rồi VALIDATE như bản
//     tổng quát).
//
// table/constraintName/column/values là hằng số trong code Go (SSOT ở internal/model), không phải input người dùng.
func buildGrowOnlyCheckConstraintSQL(table, constraintName, column string, values []string) string {
	quoted := make([]string, len(values))
	conditions := make([]string, 0, len(values))
	for i, v := range values {
		quoted[i] = "'" + v + "'"
		conditions = append(conditions, fmt.Sprintf("def LIKE '%%''%s''%%'", v))
	}
	return fmt.Sprintf(`
		DO $$
		DECLARE
			def text;
			vals text;
		BEGIN
			SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
			WHERE conname = '%[1]s' AND conrelid = '%[2]s'::regclass;
			IF def IS NOT NULL AND %[3]s THEN
				RETURN;
			END IF;
			SELECT string_agg(quote_literal(v), ', ' ORDER BY v) INTO vals FROM (
				SELECT unnest(ARRAY[%[4]s]::text[]) AS v
				UNION
				SELECT m[1] FROM regexp_matches(COALESCE(def, ''), '''([^'']+)''', 'g') AS m
			) x;
			EXECUTE 'ALTER TABLE %[2]s DROP CONSTRAINT IF EXISTS %[1]s';
			EXECUTE 'ALTER TABLE %[2]s ADD CONSTRAINT %[1]s CHECK (%[5]s IN (' || vals || ')) NOT VALID';
			BEGIN
				EXECUTE 'ALTER TABLE %[2]s VALIDATE CONSTRAINT %[1]s';
			EXCEPTION WHEN check_violation THEN
				RAISE WARNING '%[1]s: con dong ngoai danh sach, constraint giu NOT VALID (van chan ghi moi)';
			END;
		END $$;
	`, constraintName, table, strings.Join(conditions, "\n\t\t\t\t  AND "), strings.Join(quoted, ", "), column)
}

// ensureAssignmentManageIndexes: index cho quản lý bài tập (chỉ thêm, IF NOT EXISTS):
//   - idx_submissions_latest: "bài nộp mới nhất mỗi học viên" (DISTINCT ON assignment_id, user_id ORDER BY created_at DESC,
//     id DESC) của trang việc cần làm / badge / danh sách học viên;
//   - idx_submissions_regrade_mark: bài đang chờ chấm lại (một phần rất nhỏ của bảng).
func ensureAssignmentManageIndexes(db *gorm.DB) error {
	for _, stmt := range []string{
		`CREATE INDEX IF NOT EXISTS idx_submissions_latest ON submissions (assignment_id, user_id, created_at DESC, id DESC) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_submissions_regrade_mark ON submissions (assignment_id) WHERE regrade_requested_at IS NOT NULL AND deleted_at IS NULL`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("assignment manage index: %w", err)
		}
	}
	return nil
}
