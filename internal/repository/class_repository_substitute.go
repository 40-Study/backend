package repository

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// IsSubstituteInClass: userID là người dạy thay của ít nhất một buổi CHƯA HUỶ của lớp.
func (r *ClassRepository) IsSubstituteInClass(ctx context.Context, classID, userID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.ClassSession{}).
		Where("class_id = ? AND substitute_teacher_id = ? AND status <> ?", classID, userID, model.SessionCancelled).
		Where("EXISTS (SELECT 1 FROM classes c WHERE c.id = class_sessions.class_id AND c.deleted_at IS NULL)").
		Limit(1).Count(&n).Error
	return n > 0, err
}

// IsSubstituteForLivestream: userID là người dạy thay của buổi học (chưa huỷ) gắn với phiên livestream này.
func (r *ClassRepository) IsSubstituteForLivestream(ctx context.Context, livestreamSessionID, userID uuid.UUID) (bool, error) {
	var n int64
	// class_id của buổi học phải trùng class_id của phiên live, để một liên kết sai lớp không mở nhầm phòng.
	err := r.db.WithContext(ctx).Model(&model.ClassSession{}).
		Where("livestream_session_id = ? AND substitute_teacher_id = ? AND status <> ?", livestreamSessionID, userID, model.SessionCancelled).
		Where("EXISTS (SELECT 1 FROM livestream_sessions ls WHERE ls.id = class_sessions.livestream_session_id AND ls.class_id = class_sessions.class_id AND ls.deleted_at IS NULL)").
		Limit(1).Count(&n).Error
	return n > 0, err
}
