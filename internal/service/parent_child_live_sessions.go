package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// ListChildLiveSessions: buổi live của các lớp con đang học, để phụ huynh mở bản ghi buổi đã kết thúc
// (GET /livestream/:id/recordings cho phụ huynh có liên kết active cùng luật). Chỉ cần liên kết active, không cần
// can_view_progress: xem lại buổi học là quyền đọc riêng, theo quyết định sản phẩm. page_size 1-100 như GET /livestream.
func (s *ParentChildService) ListChildLiveSessions(ctx context.Context, parentID, childID uuid.UUID, statuses []string, page, pageSize int) (*dto.ParentChildLiveSessionsResponseDto, error) {
	if _, err := verifyParentChildRelation(ctx, s.parentStudentRepo, parentID, childID); err != nil {
		return nil, err
	}
	page = utils.ClampPage(page)
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	sessions, extras, total, err := s.readRepo.ListChildLiveSessions(ctx, parentID, childID, statuses, page, pageSize)
	if err != nil {
		return nil, fmt.Errorf("failed to list child live sessions: %w", err)
	}
	now := s.now()
	data := make([]dto.ParentChildLiveSessionDto, len(sessions))
	for i, ls := range sessions {
		ex := extras[ls.ID]
		data[i] = dto.ParentChildLiveSessionDto{
			ID: ls.ID, Title: ls.Title, ClassID: ls.ClassID, ClassName: ex.ClassName, Status: string(ls.EffectiveStatus(now)),
			ScheduledAt: ls.ScheduledAt, ScheduledEndAt: ls.ScheduledEndAt, StartedAt: ls.StartedAt, EndedAt: ls.EndedAt,
			HasRecording: ex.HasRecording,
		}
	}
	return &dto.ParentChildLiveSessionsResponseDto{Data: data, Total: total, Page: page, PageSize: pageSize}, nil
}
