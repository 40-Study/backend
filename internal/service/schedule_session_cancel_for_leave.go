package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// CancelSessionForLeave huỷ một buổi vì giảng viên nghỉ mà không có người dạy thay, đi đúng đường huỷ-dồn-bài của lịch
// (cancelWithLessonShift): bài dồn sang buổi sau, thêm buổi bù khi buổi có bài, báo giảng viên, học viên và phụ huynh. Quyền đã được
// luồng duyệt đơn xét (người duyệt hoặc chính giảng viên của lớp cá nhân), nên không xét lại quyền ghi lịch ở đây.
func (s *ScheduleService) CancelSessionForLeave(ctx context.Context, sessionID, actorID uuid.UUID, reason string) (*dto.SessionCancelResultDTO, error) {
	session, err := s.sessionClass(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	result, _, err := s.cancelWithLessonShift(ctx, session.ID, session.ClassID, actorID, reason, time.Now(), nil)
	return result, err
}
