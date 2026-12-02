package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// ManageableSession / ViewableSession (lane BE-LIVE-GAME, C3): mở luật quyền SẴN CÓ của phiên live cho
// LivestreamRecordingService — không viết lại định nghĩa "host/GV" hay "thành viên". Quản trị = canManageSession
// (host, GV lớp/instructor khoá, admin); xem = ensureMemberOfSession (như GET /livestream/:id), admin luôn xem được,
// cộng phụ huynh có liên kết active của học viên lớp với buổi đã kết thúc (SetParentRecordingViewer).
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
	if isAdmin {
		return session, nil
	}
	err = s.ensureMemberOfSession(ctx, userID, session)
	if errors.Is(err, ErrNotSessionMember) && s.parentRecordingViewer != nil {
		// Phụ huynh có liên kết active với một học viên active của lớp: chỉ XEM bản ghi buổi đã kết thúc. Hàm này chỉ
		// được LivestreamRecordingService.List gọi, nên không mở đường vào phòng, chat hay bảng trắng.
		ok, perr := s.parentRecordingViewer.ParentCanViewSessionRecordings(ctx, userID, session.ID)
		if perr != nil {
			return nil, fmt.Errorf("failed to verify parent access: %w", perr)
		}
		if ok {
			return session, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return session, nil
}

// ParentRecordingViewer: luật "phụ huynh xem bản ghi của con" (repository.ParentChildReadRepository).
type ParentRecordingViewer interface {
	ParentCanViewSessionRecordings(ctx context.Context, parentID, sessionID uuid.UUID) (bool, error)
}

// SetParentRecordingViewer nối luật phụ huynh vào ViewableSession. nil (chưa nối) = đóng: phụ huynh nhận 403 như cũ.
func (s *LivestreamService) SetParentRecordingViewer(v ParentRecordingViewer) {
	s.parentRecordingViewer = v
}

// SetRecordingActiveSource: nguồn cờ active_recording của GET /livestream/:id từ bảng livestream_recordings (ngoài cờ
// ActiveRecording của phòng LiveKit, vốn chỉ có khi phiên live và LiveKit trả lời). nil = chỉ dùng cờ của LiveKit.
func (s *LivestreamService) SetRecordingActiveSource(fn func(ctx context.Context, sessionID uuid.UUID) bool) {
	s.recordingActive = fn
}
