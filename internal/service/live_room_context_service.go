package service

// Ngữ cảnh phòng live cho tool MCP của giảng viên (chat, người trong phòng, câu hỏi nhanh, mức tập trung). Quyền xem =
// quyền quản trị buổi live đang dùng cho chat (EnsureSessionManage: host, giáo viên lớp, instructor khoá, giáo viên dạy
// thay). Tóm tắt do AI của giảng viên làm; server chỉ đọc và trả dữ liệu đã làm sạch, không gọi mô hình nào.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	// Tin nhắn trả về cho tool đọc chat là nội dung không tin cậy của học sinh nên bị cắt.
	liveChatMessageRunes = 500
	// Mặc định/tối đa của tool đọc chat MCP.
	LiveChatDefaultLimit = 100
	LiveChatMaxLimit     = 300

	liveRoomMaxParticipants = 200
	liveRoomMaxAttention    = 200
	liveRoomNameRunes       = 100
)

// liveSessionManager: nguồn sự thật duy nhất "người này quản trị được buổi live" (LivestreamService.EnsureSessionManage).
type liveSessionManager interface {
	EnsureSessionManage(ctx context.Context, sessionID, userID uuid.UUID) error
}

// liveRoomPolls: đọc câu hỏi nhanh của phiên theo góc nhìn người quản trị (LivePollService).
type liveRoomPolls interface {
	ManagerOverview(ctx context.Context, userID, sessionID uuid.UUID) ([]dto.LivePollDTO, error)
}

type LiveRoomContextService struct {
	chat         repository.ChatMessageRepositoryInterface
	sessions     repository.LivestreamRepositoryInterface
	participants repository.ParticipantRepositoryInterface
	attention    repository.LiveAttentionRepositoryInterface
	polls        liveRoomPolls
	access       liveSessionManager
}

func NewLiveRoomContextService(chat repository.ChatMessageRepositoryInterface, sessions repository.LivestreamRepositoryInterface,
	participants repository.ParticipantRepositoryInterface, attention repository.LiveAttentionRepositoryInterface,
	polls liveRoomPolls, access liveSessionManager) *LiveRoomContextService {
	return &LiveRoomContextService{chat: chat, sessions: sessions, participants: participants, attention: attention, polls: polls, access: access}
}

// authorize kiểm quyền quản trị buổi live rồi trả buổi đó.
func (s *LiveRoomContextService) authorize(ctx context.Context, actor, sessionID uuid.UUID) (*model.LivestreamSession, error) {
	if err := s.access.EnsureSessionManage(ctx, sessionID, actor); err != nil {
		return nil, err
	}
	session, err := s.sessions.GetByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrSessionNotFound
	}
	return session, nil
}

// RecentChat: tin nhắn chat gần đây của buổi (cho tool MCP get_livestream_chat), cũ -> mới. Tên hiển thị, nội dung, giờ,
// ghim, tin được trả lời; không có email, SĐT hay id người dùng.
func (s *LiveRoomContextService) RecentChat(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time, limit int) (*dto.LiveChatDTO, error) {
	if limit < 1 || limit > LiveChatMaxLimit {
		limit = LiveChatDefaultLimit
	}
	if _, err := s.authorize(ctx, actor, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.chat.ListRecentBySession(ctx, sessionID, since, limit)
	if err != nil {
		return nil, err
	}
	out := &dto.LiveChatDTO{SessionID: sessionID.String(), Messages: make([]dto.LiveChatMessageDTO, 0, len(rows))}
	for _, m := range rows {
		item := dto.LiveChatMessageDTO{ID: m.ID.String(), UserName: userDisplayName(m.User), Message: liveChatClip(liveChatSanitizeText(m.Message), liveChatMessageRunes),
			CreatedAt: m.CreatedAt.Format(time.RFC3339), IsPinned: m.IsPinned}
		if m.ParentID != nil {
			parent := m.ParentID.String()
			item.ParentID = &parent
		}
		out.Messages = append(out.Messages, item)
	}
	out.Count = len(out.Messages)
	return out, nil
}
