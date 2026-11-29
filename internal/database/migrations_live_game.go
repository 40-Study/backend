package database

import "study.com/v1/internal/model"

// liveGamePostMigrations (lane BE-LIVE-GAME, C3): index/constraint AutoMigrate không tự làm được cho ghi hình live và
// đổi xu lấy voucher. Idempotent (IF NOT EXISTS) như các câu khác trong RunPostMigrations.
func liveGamePostMigrations() []struct {
	name string
	sql  string
} {
	return []struct {
		name string
		sql  string
	}{
		{
			// Một phiên chỉ có MỘT bản ghi đang mở; chặn ở DB để hai request "bắt đầu ghi" song song không cùng tạo
			// egress. Điều kiện WHERE dùng chung hằng với truy vấn tìm bản ghi đang mở (model.RecordingOpenStatusesSQL).
			name: "partial unique idx_live_rec_one_open on livestream_recordings (C3)",
			sql: `CREATE UNIQUE INDEX IF NOT EXISTS idx_live_rec_one_open
				ON livestream_recordings (livestream_session_id) WHERE ` + model.RecordingOpenStatusesSQL + ` AND deleted_at IS NULL;`,
		},
	}
}
