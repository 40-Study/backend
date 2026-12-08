package service

// Tool MCP/AI cho giảng viên đọc ngữ cảnh buổi live của chính mình: tìm buổi, chat, người trong phòng, câu hỏi nhanh và
// mức tập trung. Quyền do LiveRoomContextService kiểm (cùng luật "quản trị buổi live" với chat trên web); session_id là mã
// buổi livestream (get_my_livestream_sessions hoặc livestream_session_id của get_class_sessions). Việc tóm tắt do AI của
// giảng viên làm; máy chủ chỉ trả dữ liệu.

import (
	"context"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

type aiManageLiveRoom interface {
	RecentChat(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time, limit int) (*dto.LiveChatDTO, error)
	Overview(ctx context.Context, actor, sessionID uuid.UUID) (*dto.LiveRoomOverviewDTO, error)
}

const (
	aiMyLiveSessionPages = 4
	aiMyLiveSessionLimit = 30
)

func init() {
	teacher := []string{"TEACHER"}
	aiPlatformTools["get_livestream_chat"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolLivestreamChat}
	aiPlatformTools["get_livestream_room_overview"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolLivestreamRoomOverview}
	aiPlatformTools["get_my_livestream_sessions"] = aiToolSpec{roles: teacher, run: (*AIPlatformToolService).toolMyLivestreamSessions}
}

// liveChatArgs đọc session_id bắt buộc và since (RFC3339) tuỳ chọn.
func liveChatArgs(args aiToolArgs) (uuid.UUID, *time.Time, error) {
	id, err := args.id("session_id", "buổi livestream")
	if err != nil {
		return uuid.Nil, nil, err
	}
	raw := args.str("since")
	if raw == "" {
		return id, nil, nil
	}
	since, err := ParseLiveSince(raw)
	if err != nil {
		return uuid.Nil, nil, aiToolErr(AIToolInvalidArgs, "`since` phải là thời điểm dạng RFC3339, nên gửi giờ UTC có hậu tố Z, ví dụ 2026-12-08T02:30:00Z.")
	}
	return id, &since, nil
}

// toolLivestreamChat: tin nhắn chat gần đây của một buổi live (cũ -> mới), mặc định 100, tối đa 300.
func (s *AIPlatformToolService) toolLivestreamChat(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.LiveRoom == nil {
		return nil, errAIToolDependency
	}
	id, since, err := liveChatArgs(args)
	if err != nil {
		return nil, err
	}
	return s.manage.LiveRoom.RecentChat(ctx, actor.UserID, id, since, args.intIn("limit", LiveChatDefaultLimit, 1, LiveChatMaxLimit))
}

// toolLivestreamRoomOverview: người trong phòng, câu hỏi nhanh (kèm ai chọn gì) và mức tập trung của một buổi live.
func (s *AIPlatformToolService) toolLivestreamRoomOverview(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.LiveRoom == nil {
		return nil, errAIToolDependency
	}
	id, err := args.id("session_id", "buổi livestream")
	if err != nil {
		return nil, err
	}
	return s.manage.LiveRoom.Overview(ctx, actor.UserID, id)
}

// toolMyLivestreamSessions: các buổi live giảng viên quản trị đang diễn ra, sắp diễn ra trong 1 ngày và đã diễn ra gần đây
// (mới nhất trước), kèm session_id để gọi các tool buổi live. Lấy từ cùng danh sách trang lịch dùng rồi giữ lại các buổi
// mà EnsureSessionManage cho phép, nên chỉ có buổi giảng viên thật sự quản trị được.
func (s *AIPlatformToolService) toolMyLivestreamSessions(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.d.Livestream == nil {
		return nil, errAIToolDependency
	}
	days := args.intIn("days_back", 7, 1, 30)
	status := args.str("status")
	now := s.now()
	from, until := now.AddDate(0, 0, -days), now.AddDate(0, 0, 1)

	var picked []dto.LivestreamResponseDTO
	starts := map[uuid.UUID]time.Time{}
collect:
	for page := 1; page <= aiMyLiveSessionPages; page++ {
		list, err := s.d.Livestream.GetAll(ctx, actor.UserID, false, page, 50, "", nil, nil, nil)
		if err != nil {
			return nil, err
		}
		for _, live := range list.Data {
			start, ok := aiLiveStart(live)
			if !ok || live.Status == "cancelled" || (status != "" && live.Status != status) {
				continue
			}
			if live.Status != "live" && (start.Before(from) || start.After(until)) {
				continue
			}
			if s.d.Livestream.EnsureSessionManage(ctx, live.ID, actor.UserID) != nil {
				continue
			}
			starts[live.ID] = start
			picked = append(picked, live)
			if len(picked) >= aiMyLiveSessionLimit {
				break collect
			}
		}
		if int64(page*50) >= list.Total {
			break
		}
	}
	sort.SliceStable(picked, func(i, j int) bool { return starts[picked[i].ID].After(starts[picked[j].ID]) })
	classIDs := make([]string, 0, len(picked))
	for _, live := range picked {
		classIDs = append(classIDs, live.ClassID.String())
	}
	classes := s.classInfo(ctx, classIDs)
	rows := make([]map[string]interface{}, 0, len(picked))
	for _, live := range picked {
		start := starts[live.ID].In(vnZone)
		row := map[string]interface{}{"session_id": live.ID, "title": aiClip(liveChatSanitizeText(live.Title), 200), "status": live.Status, "class_id": live.ClassID,
			"date": start.Format(aiToolDateLayout), "start_time": start.Format("15:04")}
		if end, err := time.Parse(time.RFC3339, aiStrPtr(live.ScheduledEndAt)); err == nil {
			row["end_time"] = end.In(vnZone).Format("15:04")
		}
		if live.StartedAt != nil {
			row["started_at"] = *live.StartedAt
		}
		if live.EndedAt != nil {
			row["ended_at"] = *live.EndedAt
		}
		if info := classes[live.ClassID.String()]; info != nil {
			row["class_name"] = info.ClassName
		}
		rows = append(rows, row)
	}
	return map[string]interface{}{"sessions": rows}, nil
}
