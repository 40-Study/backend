package service

import (
	"context"

	"github.com/google/uuid"
)

// CancelJoinRequest: người dùng tự huỷ yêu cầu xin vào nhóm (PRIVATE/SECRET) đang chờ duyệt của chính mình.
// Không có yêu cầu đang chờ (chưa xin, đã được duyệt/từ chối, hoặc nhóm không tồn tại) đều là
// ErrGroupNoPendingRequest, nên route này không cho biết nhóm có tồn tại hay không.
func (s *GroupService) CancelJoinRequest(ctx context.Context, userID, groupID uuid.UUID) error {
	deleted, err := s.joinRequestRepo.DeletePendingByGroupAndUser(ctx, groupID, userID)
	if err != nil {
		return err
	}
	if !deleted {
		return ErrGroupNoPendingRequest
	}
	return nil
}
