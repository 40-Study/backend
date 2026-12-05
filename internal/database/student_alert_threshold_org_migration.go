package database

// studentAlertThresholdOrgPostMigrations: cấp "org" cho ngưỡng cảnh báo học viên (ORG-2.3, ngưỡng mặc định của tổ chức).
// AutoMigrate tự thêm cột student_alert_thresholds.organization_id và unique index uq_alert_threshold_org, nhưng KHÔNG sửa
// CHECK đã có trên DB cũ, nên ở đây gỡ hai CHECK cũ (scope IN (...) và chk_alert_threshold_scope_keys) rồi tạo lại có cấp org.
// Chỉ chạy khi CHECK chưa nhắc tới 'org' (idempotent, không đụng lại mỗi lần khởi động); bảng chưa có thì bỏ qua (DB mới được
// AutoMigrate tạo đúng ngay từ tag). Backend bản cũ khởi động lại trên DB dùng chung không gỡ được CHECK mới (constraint đã có
// tên, GORM chỉ thêm khi thiếu), nên dòng cấp org vẫn hợp lệ.
func studentAlertThresholdOrgPostMigrations() []struct {
	name string
	sql  string
} {
	return []struct {
		name string
		sql  string
	}{
		{
			name: "student_alert_thresholds: cho phép cấp org (CHECK scope + khoá theo cấp)",
			sql: `DO $$
DECLARE c record;
BEGIN
  IF to_regclass('student_alert_thresholds') IS NULL THEN RETURN; END IF;
  -- Lọc theo bảng trong CTE MATERIALIZED trước rồi mới gọi pg_get_constraintdef: nếu để chung WHERE, planner có thể gọi
  -- pg_get_constraintdef trên constraint của schema khác đang bị xoá song song (test chạy nhiều schema tạm) và lỗi
  -- "could not open relation with OID".
  IF EXISTS (WITH cs AS MATERIALIZED (SELECT oid, conname FROM pg_constraint
               WHERE conrelid = to_regclass('student_alert_thresholds') AND contype = 'c')
             SELECT 1 FROM cs WHERE conname = 'chk_alert_threshold_scope_keys'
               AND pg_get_constraintdef(cs.oid) LIKE '%''org''%') THEN RETURN; END IF;
  FOR c IN WITH cs AS MATERIALIZED (SELECT oid, conname FROM pg_constraint
             WHERE conrelid = to_regclass('student_alert_thresholds') AND contype = 'c')
           SELECT conname FROM cs WHERE pg_get_constraintdef(cs.oid) LIKE '%scope%'
  LOOP
    EXECUTE format('ALTER TABLE student_alert_thresholds DROP CONSTRAINT %I', c.conname);
  END LOOP;
  ALTER TABLE student_alert_thresholds ADD CONSTRAINT chk_student_alert_thresholds_scope
    CHECK (scope IN ('teacher', 'class', 'student', 'org'));
  ALTER TABLE student_alert_thresholds ADD CONSTRAINT chk_alert_threshold_scope_keys CHECK (
    (scope = 'teacher' AND teacher_id IS NOT NULL AND class_id IS NULL AND student_id IS NULL AND organization_id IS NULL) OR
    (scope = 'class' AND class_id IS NOT NULL AND teacher_id IS NULL AND student_id IS NULL AND organization_id IS NULL) OR
    (scope = 'student' AND class_id IS NOT NULL AND student_id IS NOT NULL AND teacher_id IS NULL AND organization_id IS NULL) OR
    (scope = 'org' AND organization_id IS NOT NULL AND teacher_id IS NULL AND class_id IS NULL AND student_id IS NULL));
END $$;`,
		},
	}
}
