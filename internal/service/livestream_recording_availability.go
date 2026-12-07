package service

import (
	"context"

	"github.com/google/uuid"
)

// LiveRecordingAvailable báo cho người quản lý phiên biết máy chủ có ghi hình trong phòng được không (Egress đã cấu
// hình), để web khoá nút "Ghi hình" thay vì để GV bấm rồi mới nhận 503 RECORDING_UNAVAILABLE.
// Trả nil khi người gọi không quản lý được phiên: như Start, người ngoài không được biết máy chủ đã bật Egress hay chưa.
func (s *LivestreamRecordingService) LiveRecordingAvailable(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) *bool {
	if s.access == nil {
		return nil
	}
	if _, err := s.access.ManageableSession(ctx, userID, isAdmin, sessionID); err != nil {
		return nil
	}
	available := s.egress != nil
	return &available
}
