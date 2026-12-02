package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

const dateLayout = "2006-01-02"

// ListSubstituteSessionsInClass: các buổi CHƯA HUỶ của lớp (chưa xoá mềm) mà userID được chỉ định dạy thay, có ngày trong
// [from, to]. Người gọi lọc tiếp theo giờ chính xác (cửa sổ truy cập của người dạy thay); khoảng ngày chỉ để danh sách ngắn.
func (r *ClassRepository) ListSubstituteSessionsInClass(ctx context.Context, classID, userID uuid.UUID, from, to time.Time) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Where("class_id = ? AND substitute_teacher_id = ? AND status <> ?", classID, userID, model.SessionCancelled).
		Where("date BETWEEN ?::date AND ?::date", from.Format(dateLayout), to.Format(dateLayout)).
		Where("EXISTS (SELECT 1 FROM classes c WHERE c.id = class_sessions.class_id AND c.deleted_at IS NULL)").
		Find(&sessions).Error
	return sessions, err
}

// ListSubstituteSessionsForLivestream: như ListSubstituteSessionsInClass nhưng chỉ các buổi gắn với phiên live này. class_id
// của buổi phải trùng class_id của phiên live, để một liên kết sai lớp không mở nhầm phòng.
func (r *ClassRepository) ListSubstituteSessionsForLivestream(ctx context.Context, livestreamSessionID, userID uuid.UUID, from, to time.Time) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Where("livestream_session_id = ? AND substitute_teacher_id = ? AND status <> ?", livestreamSessionID, userID, model.SessionCancelled).
		Where("date BETWEEN ?::date AND ?::date", from.Format(dateLayout), to.Format(dateLayout)).
		Where("EXISTS (SELECT 1 FROM livestream_sessions ls WHERE ls.id = class_sessions.livestream_session_id AND ls.class_id = class_sessions.class_id AND ls.deleted_at IS NULL)").
		Find(&sessions).Error
	return sessions, err
}
