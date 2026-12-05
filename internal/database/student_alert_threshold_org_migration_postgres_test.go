package database

// Cấp "org" của ngưỡng cảnh báo (ORG-2.3): DB mới có CHECK đúng ngay từ tag; DB cũ (CHECK chỉ có ba cấp) được sửa bởi post-migration
// rồi migrate lại không đổi gì (idempotent). Mỗi tổ chức một dòng cấp org, dòng cấp org không được mang khoá của cấp khác.

import (
	"testing"

	"study.com/v1/internal/testutil/pgtest"
)

const orgThresholdUser = "00000000-0000-0000-0000-0000000000d1"
const orgThresholdOrg = "00000000-0000-0000-0000-0000000000d2"

func TestStudentAlertThresholdOrgScope_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := db.Exec(`INSERT INTO users (id, email, password_hash, user_name) VALUES (?, 'org-threshold@t.test', 'x', 'org-threshold')`, orgThresholdUser).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO organizations (id, name) VALUES (?, 'Org ngưỡng')`, orgThresholdOrg).Error; err != nil {
		t.Fatal(err)
	}
	check := func(label string) {
		t.Helper()
		if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, organization_id, absent_consecutive, updated_by) VALUES ('org', ?, 4, ?)`, orgThresholdOrg, orgThresholdUser).Error; err != nil {
			t.Fatalf("%s: dòng cấp org hợp lệ bị chặn: %v", label, err)
		}
		if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, organization_id, updated_by) VALUES ('org', ?, ?)`, orgThresholdOrg, orgThresholdUser).Error; err == nil {
			t.Fatalf("%s: hai dòng cấp org cho cùng tổ chức phải bị unique chặn", label)
		}
		if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, updated_by) VALUES ('org', ?)`, orgThresholdUser).Error; err == nil {
			t.Fatalf("%s: dòng cấp org thiếu organization_id phải bị CHECK chặn", label)
		}
		if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, teacher_id, organization_id, updated_by) VALUES ('teacher', ?, ?, ?)`, orgThresholdUser, orgThresholdOrg, orgThresholdUser).Error; err == nil {
			t.Fatalf("%s: dòng cấp giảng viên mang organization_id phải bị CHECK chặn", label)
		}
		if err := db.Exec(`DELETE FROM student_alert_thresholds`).Error; err != nil {
			t.Fatal(err)
		}
	}
	check("DB mới")

	// DB cũ: trả CHECK về ba cấp như trước ORG-2.3 rồi chạy lại post-migration.
	for _, stmt := range []string{
		`ALTER TABLE student_alert_thresholds DROP CONSTRAINT IF EXISTS chk_alert_threshold_scope_keys`,
		`ALTER TABLE student_alert_thresholds DROP CONSTRAINT IF EXISTS chk_student_alert_thresholds_scope`,
		`ALTER TABLE student_alert_thresholds ADD CONSTRAINT chk_student_alert_thresholds_scope CHECK (scope IN ('teacher', 'class', 'student'))`,
		`ALTER TABLE student_alert_thresholds ADD CONSTRAINT chk_alert_threshold_scope_keys CHECK (
		  (scope = 'teacher' AND teacher_id IS NOT NULL AND class_id IS NULL AND student_id IS NULL) OR
		  (scope = 'class' AND class_id IS NOT NULL AND teacher_id IS NULL AND student_id IS NULL) OR
		  (scope = 'student' AND class_id IS NOT NULL AND student_id IS NOT NULL AND teacher_id IS NULL))`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, organization_id, updated_by) VALUES ('org', ?, ?)`, orgThresholdOrg, orgThresholdUser).Error; err == nil {
		t.Fatal("tiền đề sai: CHECK cũ phải chặn cấp org")
	}
	for round := 1; round <= 2; round++ { // lần 2 phải là no-op
		for _, m := range studentAlertThresholdOrgPostMigrations() {
			if err := db.Exec(m.sql).Error; err != nil {
				t.Fatalf("post-migration lần %d: %v", round, err)
			}
		}
	}
	check("DB cũ sau post-migration")
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate lại: %v", err)
	}
}
