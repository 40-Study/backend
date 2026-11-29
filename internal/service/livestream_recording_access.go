package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// ManageableSession / ViewableSession (lane BE-LIVE-GAME, C3): mở luật quyền SẴN CÓ của phiên live cho
// LivestreamRecordingService — không viết lại định nghĩa "host/GV" hay "thành viên". Quản trị = canManageSession
// (host, GV lớp/instructor khoá, admin); xem = ensureMemberOfSession (như GET /livestream/:id), admin luôn xem được.
func (s *LivestreamService) ManageableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	return s.getManageableSession(ctx, userID, isAdmin, sessionID)
}

func (s *LivestreamService) ViewableSession(ctx context.Context, userID uuid.UUID, isAdmin bool, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	session, err := s.repo.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	if !isAdmin {
		if err := s.ensureMemberOfSession(ctx, userID, session); err != nil {
			return nil, err
		}
	}
	return session, nil
}

// SetRecordingActiveSource: nguồn cờ active_recording của GET /livestream/:id từ bảng livestream_recordings (ngoài cờ
// ActiveRecording của phòng LiveKit, vốn chỉ có khi phiên live và LiveKit trả lời). nil = chỉ dùng cờ của LiveKit.
func (s *LivestreamService) SetRecordingActiveSource(fn func(ctx context.Context, sessionID uuid.UUID) bool) {
	s.recordingActive = fn
}
