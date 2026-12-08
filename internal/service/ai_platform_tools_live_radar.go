package service

// Tool MCP/AI đọc chat buổi live và radar câu hỏi cho giảng viên của buổi đó. Quyền do LiveQuestionRadarService kiểm
// (cùng luật "quản trị buổi live" với chat trên web); session_id là mã buổi livestream (livestream_session_id của get_class_sessions).

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

type aiManageLiveRadar interface {
	Radar(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time) (*dto.QuestionRadarDTO, error)
	RecentChat(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time, limit int) (*dto.LiveChatDTO, error)
}

func init() {
	teacher := []string{"TEACHER"}
	aiPlatformTools["get_livestream_chat"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolLivestreamChat}
	aiPlatformTools["get_livestream_question_radar"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolLivestreamQuestionRadar}
}

// liveRadarArgs đọc session_id bắt buộc và since (RFC3339) tuỳ chọn.
func liveRadarArgs(args aiToolArgs) (uuid.UUID, *time.Time, error) {
	id, err := args.id("session_id", "buổi livestream")
	if err != nil {
		return uuid.Nil, nil, err
	}
	raw := args.str("since")
	if raw == "" {
		return id, nil, nil
	}
	since, err := ParseRadarSince(raw)
	if err != nil {
		return uuid.Nil, nil, aiToolErr(AIToolInvalidArgs, "`since` phải là thời điểm dạng RFC3339, nên gửi giờ UTC có hậu tố Z, ví dụ 2026-12-08T02:30:00Z.")
	}
	return id, &since, nil
}

// toolLivestreamChat: tin nhắn chat gần đây của một buổi live (cũ -> mới), mặc định 100, tối đa 300.
func (s *AIPlatformToolService) toolLivestreamChat(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.LiveRadar == nil {
		return nil, errAIToolDependency
	}
	id, since, err := liveRadarArgs(args)
	if err != nil {
		return nil, err
	}
	return s.manage.LiveRadar.RecentChat(ctx, actor.UserID, id, since, args.intIn("limit", LiveChatDefaultLimit, 1, LiveChatMaxLimit))
}

// toolLivestreamQuestionRadar: các chủ đề câu hỏi trong chat của buổi live kèm số lượng.
func (s *AIPlatformToolService) toolLivestreamQuestionRadar(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.LiveRadar == nil {
		return nil, errAIToolDependency
	}
	id, since, err := liveRadarArgs(args)
	if err != nil {
		return nil, err
	}
	return s.manage.LiveRadar.Radar(ctx, actor.UserID, id, since)
}
