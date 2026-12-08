package service

// Danh sách buổi live giảng viên quản trị được (tool MCP get_my_livestream_sessions): một truy vấn SQL lọc theo quyền,
// cửa sổ thời gian và trạng thái, sắp theo giờ, kèm tên lớp.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/repository"
)

// MySessions: buổi chưa huỷ mà actor quản trị được (chủ buổi, giảng viên lớp, người tạo lớp, instructor khoá, người dạy
// thay khi cửa sổ truy cập đang mở), đang diễn ra hoặc có giờ bắt đầu trong [from, until], lọc status nếu có, mới nhất
// trước, tối đa limit. Lỗi truy vấn trả nguyên văn, không bỏ qua im lặng.
func (s *LiveRoomContextService) MySessions(ctx context.Context, actor uuid.UUID, now time.Time, from, until time.Time, status string, limit int) ([]repository.LiveManageableSession, error) {
	return s.read.ManageableSessions(ctx, repository.LiveManageableFilter{
		UserID: actor, From: from, Until: until, Status: status, Limit: limit,
		SubstituteStartsBefore: now.Add(substituteAccessLead), SubstituteEndsAfter: now.Add(-substituteAccessGrace),
	})
}
