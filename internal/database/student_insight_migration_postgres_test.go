package database

// Bảng mới của quản lý học viên (student_alert_thresholds, student_alerts, learning_inactivity_notices): migrate hai lần
// không lỗi (DB dùng chung tự migrate mỗi lần khởi động), có đủ unique partial index chống trùng và CHECK khoá theo cấp.

import (
	"strings"
	"testing"

	"study.com/v1/internal/testutil/pgtest"
)

func TestStudentInsightTables_MigrateIdempotent_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate lần 2: %v", err)
	}
	for _, idx := range []string{"uq_student_alerts_open", "uq_student_alerts_occurrence", "uq_alert_threshold_teacher",
		"uq_alert_threshold_class", "uq_alert_threshold_student", "idx_learning_inactivity_notices_notice_key", "idx_session_attendances_updated_at"} {
		var def string
		if err := db.Raw(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = ?`, idx).Scan(&def).Error; err != nil || def == "" {
			t.Fatalf("thiếu index %s (%v)", idx, err)
		}
	}
	var openDef string
	db.Raw(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = 'uq_student_alerts_open'`).Scan(&openDef)
	if !strings.Contains(openDef, "WHERE") {
		t.Fatalf("uq_student_alerts_open phải là partial index: %s", openDef)
	}
	if err := db.Exec(`INSERT INTO users (id, email, password_hash, user_name) VALUES
		('00000000-0000-0000-0000-0000000000c1', 'insight-mig@t.test', 'x', 'insight-mig')`).Error; err != nil {
		t.Fatal(err)
	}
	// scope teacher mà thiếu teacher_id -> CHECK chặn.
	if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, updated_by) VALUES ('teacher', '00000000-0000-0000-0000-0000000000c1')`).Error; err == nil {
		t.Fatal("CHECK chk_alert_threshold_scope_keys không chặn dòng thiếu khoá cấp")
	}
	if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, teacher_id, updated_by) VALUES ('teacher',
		'00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000c1')`).Error; err != nil {
		t.Fatalf("dòng hợp lệ bị chặn: %v", err)
	}
	if err := db.Exec(`INSERT INTO student_alert_thresholds (scope, teacher_id, updated_by) VALUES ('teacher',
		'00000000-0000-0000-0000-0000000000c1', '00000000-0000-0000-0000-0000000000c1')`).Error; err == nil {
		t.Fatal("hai dòng cấp giảng viên cho cùng một người phải bị unique chặn")
	}
}
