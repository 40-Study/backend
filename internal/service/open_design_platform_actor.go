package service

import (
	"time"

	"github.com/google/uuid"
)

// studioRunTimeout: thời gian tối đa của một lượt Studio (khớp max_wall_clock_seconds=240 của agent studio); token sống thêm 60 s.
const studioRunTimeout = 240 * time.Second

// studioPlatformActor cấp actor token cho một lượt AI Studio để agent gọi ngược các công cụ quản lý lớp của giảng viên
// (cùng cổng và cùng token với chat). Trả "" khi chưa cấu hình bí mật dùng chung: lượt chạy như cũ, chỉ không có các công cụ đó.
func studioPlatformActor(secret string, teacher uuid.UUID, runID string, now time.Time) string {
	return MintAIActorToken(secret, teacher, "TEACHER", runID, studioRunTimeout, now)
}
