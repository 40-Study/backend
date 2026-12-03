package service

import (
	"time"

	"github.com/google/uuid"
)

// studioRunTimeout: thời gian tối đa của một lượt Studio (khớp max_wall_clock_seconds=240 của agent studio); token sống thêm 60 s.
const studioRunTimeout = 240 * time.Second

// studioPlatformActor cấp actor token cho một lượt AI Studio để agent gọi ngược các công cụ nền tảng (cùng cổng và cùng
// token với chat). Vai trong token là vai thật của người chạy: quản trị hệ thống (admin) nhận ADMIN, không mượn vai TEACHER
// (các công cụ quản lý lớp chỉ cho TEACHER nên cổng từ chối token ADMIN). Trả "" khi chưa cấu hình bí mật dùng chung:
// lượt chạy như cũ, chỉ không có các công cụ đó.
func studioPlatformActor(secret string, user uuid.UUID, admin bool, runID string, now time.Time) string {
	role := "TEACHER"
	if admin {
		role = "ADMIN"
	}
	return MintAIActorToken(secret, user, role, runID, studioRunTimeout, now)
}

// studioCallerIsAdmin: workspace do handler dựng theo vai đang dùng; chỉ bản AsAdmin mới đánh dấu quản trị hệ thống.
func studioCallerIsAdmin(workspace DesignWorkspace) bool {
	w, ok := workspace.(*OpenDesignWorkspace)
	return ok && w != nil && w.admin
}
