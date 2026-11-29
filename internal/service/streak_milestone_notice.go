package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// Lane BE-TRACK (contract C1 child_achievement): báo phụ huynh khi chuỗi ngày học của con chạm một mốc. Logic chuỗi
// vẫn là của StreakService (lane BE-LIVE-GAME); ở đây chỉ thêm mốc và đường gửi.

// streakMilestones: các mốc quen thuộc của ứng dụng học (1 tuần, 2 tuần, 1 tháng, ...). Mốc 1 ngày không báo vì quá
// thường xuyên.
var streakMilestones = map[int]bool{3: true, 7: true, 14: true, 30: true, 60: true, 100: true, 365: true}

// WithMilestoneNotifier gắn đường báo phụ huynh; nil = không gửi. Setter để không đổi chữ ký NewStreakService.
func (s *StreakService) WithMilestoneNotifier(n achievementNoticeSender) *StreakService {
	s.milestoneNotice = n
	return s
}

// notifyStreakMilestone gọi SAU khi transaction RecordActivity commit (không gửi thông báo cho một chuỗi bị rollback).
func (s *StreakService) notifyStreakMilestone(ctx context.Context, userID uuid.UUID, current int) {
	if s.milestoneNotice == nil || !streakMilestones[current] {
		return
	}
	s.milestoneNotice.NotifyAchievement(ctx, userID, nil, fmt.Sprintf("Chuỗi %d ngày học liên tục", current))
}
