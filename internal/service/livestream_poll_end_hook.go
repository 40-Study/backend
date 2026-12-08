package service

import (
	"context"

	"github.com/google/uuid"
)

// SetSessionPollCloser đăng ký hàm đóng các câu hỏi nhanh còn mở khi phiên kết thúc (LivePollService.CloseAllForSession);
// nil (test, hoặc chưa nối) = không đóng.
func (s *LivestreamService) SetSessionPollCloser(fn func(ctx context.Context, sessionID uuid.UUID)) {
	s.sessionPollCloser = fn
}

func (s *LivestreamService) closeSessionPolls(ctx context.Context, sessionID uuid.UUID) {
	if s.sessionPollCloser != nil {
		s.sessionPollCloser(ctx, sessionID)
	}
}
