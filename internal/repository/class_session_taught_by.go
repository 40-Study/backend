package repository

// class_session_taught_by.go: ghi class_sessions.taught_by, người thực sự dạy buổi (xem model.ClassSession.TaughtBy). Giá trị là
// người dạy thay của buổi, không có thì host của phòng live gắn buổi, không có thì giảng viên chính của lớp TẠI LÚC ghi. Chỉ ghi
// buổi chưa có taught_by và chưa huỷ, nên ghi lại là an toàn và không bao giờ đổi người đã được ghi.

import (
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const taughtByValueSQL = `COALESCE(cs.substitute_teacher_id,
  (SELECT ls.host_id FROM livestream_sessions ls WHERE ls.id = cs.livestream_session_id AND ls.deleted_at IS NULL),
  (SELECT tc.teacher_id FROM teacher_classes tc WHERE tc.class_id = cs.class_id AND tc.role = 'primary'
     ORDER BY tc.assigned_at, tc.id LIMIT 1))`

// stampSessionsTaughtBy ghi taught_by cho các buổi thoả điều kiện where (chuỗi cố định trong mã, tham số qua args). Điều kiện
// dùng bí danh cs của class_sessions.
func stampSessionsTaughtBy(tx *gorm.DB, where string, args ...any) error {
	return tx.Exec(`UPDATE class_sessions cs SET taught_by = `+taughtByValueSQL+`
WHERE cs.taught_by IS NULL AND cs.deleted_at IS NULL AND cs.status <> 'cancelled' AND (`+where+`)`, args...).Error
}

// StampSessionTaughtBy ghi người dạy cho một buổi (chốt hoàn tất / bắt đầu bằng tay).
func StampSessionTaughtBy(tx *gorm.DB, sessionID uuid.UUID) error {
	return stampSessionsTaughtBy(tx, "cs.id = ?", sessionID)
}

// StampSessionTaughtByLive ghi người dạy cho buổi còn mở gắn với phiên live liveID, gọi ngay trước khi chốt buổi completed.
func StampSessionTaughtByLive(tx *gorm.DB, liveID uuid.UUID) error {
	return stampSessionsTaughtBy(tx, "cs.livestream_session_id = ? AND cs.status IN ('scheduled','in_progress')", liveID)
}

// stampPastSessionsTaughtBy ghi người dạy cho các buổi đã dạy (đã hoàn tất hoặc qua giờ kết thúc theo giờ Việt Nam) của lớp, gọi
// trước khi đổi giảng viên chính để buổi đã dạy không chuyển sang người chính mới.
func stampPastSessionsTaughtBy(tx *gorm.DB, classID uuid.UUID) error {
	return stampSessionsTaughtBy(tx, `cs.class_id = ? AND (cs.status = 'completed'
  OR ((cs.date + cs.end_time) AT TIME ZONE 'Asia/Ho_Chi_Minh') <= now())`, classID)
}
