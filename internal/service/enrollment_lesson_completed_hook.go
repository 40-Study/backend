package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// LessonCompletedHook (lane BE-LIVE-GAME, C3): được gọi sau khi lưu tiến độ một bài ở trạng thái completed. Hook tự
// chịu lỗi của nó (chỉ log) — không được làm hỏng response lưu tiến độ.
type LessonCompletedHook func(ctx context.Context, userID uuid.UUID, at time.Time)

// SetLessonCompletedHook gắn hook (vd StreakService.OnLessonCompleted). nil = tắt.
func (s *EnrollmentService) SetLessonCompletedHook(hook LessonCompletedHook) {
	s.onLessonCompleted = hook
}

// notifyLessonCompleted: chuỗi ngày học tính "ngày có học", nên mọi lần lưu tiến độ của bài đã completed đều báo
// (hook idempotent theo ngày) — kể cả ôn lại bài đã xong ở ngày sau vẫn là một ngày có học.
func (s *EnrollmentService) notifyLessonCompleted(ctx context.Context, userID uuid.UUID, progress *model.LessonProgress, at time.Time) {
	if progress == nil || progress.Status != "completed" {
		return
	}
	if s.onLessonCompleted == nil {
		return
	}
	s.onLessonCompleted(ctx, userID, at)
}

// SetPointAwards nối điểm thưởng hoàn thành bài/khoá. nil = không cộng điểm.
func (s *EnrollmentService) SetPointAwards(p *PointAwardService) {
	s.points = p
}
