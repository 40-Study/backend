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
		Limit(1).Count(&n).Error
	return n > 0, err
}

// IsSubstituteForLivestream: userID là người dạy thay của buổi học (chưa huỷ) gắn với phiên livestream này.
func (r *ClassRepository) IsSubstituteForLivestream(ctx context.Context, livestreamSessionID, userID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.ClassSession{}).
		Where("livestream_session_id = ? AND substitute_teacher_id = ? AND status <> ?", livestreamSessionID, userID, model.SessionCancelled).
		Limit(1).Count(&n).Error
	return n > 0, err
}
