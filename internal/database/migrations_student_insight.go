package database

// studentInsightPostMigrations: index phụ cho quản lý học viên của giảng viên. Chỉ THÊM, idempotent (DB dùng chung tự
// migrate mỗi lần khởi động, backend bản cũ vẫn chạy được).
func studentInsightPostMigrations() []struct {
	name string
	sql  string
} {
	return []struct {
		name string
		sql  string
	}{
		{
			// Job student_alert_recent_sessions (mỗi 10 phút) tìm điểm danh vừa ghi/sửa theo updated_at.
			name: "idx_session_attendances_updated_at (student insights)",
			sql:  `CREATE INDEX IF NOT EXISTS idx_session_attendances_updated_at ON session_attendances (updated_at);`,
		},
	}
}
