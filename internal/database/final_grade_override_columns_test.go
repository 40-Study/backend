package database

// Chốt điểm giữ chỉnh sửa tay (04/12/2026): migration thêm final_grades.letter_grade_overridden/gpa_overridden phải
// idempotent và tự thêm lại cột nếu thiếu (DB tạo trước khi có cột mà AutoMigrate không chạy). Bỏ entry trong
// RunPostMigrations -> bước "thêm lại sau DROP" ĐỎ.

import (
	"testing"

	"study.com/v1/internal/testutil/pgtest"
)

func TestFinalGradeOverrideColumns_MigrationThemLaiVaIdempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	countColumns := func() int64 {
		var n int64
		if err := db.Raw(`SELECT count(*) FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = 'final_grades'
			  AND column_name IN ('letter_grade_overridden', 'gpa_overridden')
			  AND is_nullable = 'NO' AND data_type = 'boolean'`).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := countColumns(); n != 2 {
		t.Fatalf("Migrate tạo %d/2 cột cờ sửa tay boolean NOT NULL", n)
	}
	if err := db.Exec(`ALTER TABLE final_grades DROP COLUMN letter_grade_overridden, DROP COLUMN gpa_overridden`).Error; err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if err := RunPostMigrations(db); err != nil {
			t.Fatalf("RunPostMigrations lần %d: %v", i, err)
		}
		if n := countColumns(); n != 2 {
			t.Fatalf("lần %d: RunPostMigrations chỉ có %d/2 cột cờ sửa tay", i, n)
		}
	}
}
