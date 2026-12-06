package repository

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// classEndedBySessionsSQL: lớp KHÔNG có end_date nhưng đã học xong theo lịch — có start_date, đã có buổi cụ thể (chưa huỷ, chưa xoá),
// mọi buổi đều trước hôm nay và không còn lịch lặp nào sắp sinh buổi (lịch đang hoạt động, không phải lịch đã xác nhận sẵn buổi,
// chưa hết hạn). Lớp có end_date vẫn tính theo end_date; lớp chưa có buổi nào (chưa xếp lịch) KHÔNG bị coi là đã kết thúc. Bảng
// ngoài là `classes`; hai tham số `?` đều là today "2006-01-02" giờ VN (buổi + lịch lặp).
const classEndedBySessionsSQL = `(classes.end_date IS NULL AND classes.start_date IS NOT NULL
	AND EXISTS (SELECT 1 FROM class_sessions s WHERE s.class_id = classes.id AND s.deleted_at IS NULL AND s.status <> 'cancelled')
	AND NOT EXISTS (SELECT 1 FROM class_sessions s WHERE s.class_id = classes.id AND s.deleted_at IS NULL AND s.status <> 'cancelled' AND s.date >= ?::date)
	AND NOT EXISTS (SELECT 1 FROM class_schedules cs WHERE cs.class_id = classes.id AND cs.deleted_at IS NULL AND cs.is_active AND NOT cs.materialized
		AND (cs.effective_until IS NULL OR cs.effective_until >= ?::date)))`

// ClassEndedBySessions: classID là lớp không có end_date đã học xong theo lịch (xem classEndedBySessionsSQL). Cùng điều kiện với
// ListActiveClasses để kiểm một lớp cụ thể mà không lệch với danh sách lớp mở.
func (r *ClassSelectionRepository) ClassEndedBySessions(ctx context.Context, classID uuid.UUID, today string) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Class{}).
		Where("classes.id = ? AND "+classEndedBySessionsSQL, classID, today, today).Count(&n).Error
	return n > 0, err
}
