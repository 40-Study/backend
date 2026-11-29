package repository

import (
	"context"
	"time"
)

// DeleteEventsBefore xoá tối đa `batch` sự kiện thô tạo trước `cutoff` thuộc phiên ĐÃ chốt và không còn chờ tính lại
// (recompute_pending = false): kết quả đã tổng hợp nằm ở learning_sessions nên series focus / báo cáo phụ huynh không đổi.
// Phiên còn mở hoặc còn chờ tính lại giữ nguyên sự kiện — xoá đi sẽ làm lần chốt sau tính sai. Xoá theo lô để một lần
// dọn lớn không giữ khoá cả bảng trong một transaction dài. Trả số dòng đã xoá.
func (r *LearningSessionRepository) DeleteEventsBefore(ctx context.Context, cutoff time.Time, batch int) (int64, error) {
	res := r.db.WithContext(ctx).Exec(`DELETE FROM learning_session_events WHERE id IN (
		SELECT e.id FROM learning_session_events e
		JOIN learning_sessions s ON s.id = e.session_id
		WHERE e.created_at < ? AND s.ended_at IS NOT NULL AND NOT s.recompute_pending
		LIMIT ?)`, cutoff, batch)
	return res.RowsAffected, res.Error
}
