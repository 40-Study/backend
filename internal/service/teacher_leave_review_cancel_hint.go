package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// markCancelsWithoutSubstitute điền CancelsSessionWithoutSubstitute cho các đơn pending theo ĐÚNG luật của approveRow
// (leaveRequesterTeaches), để màn duyệt chỉ cảnh báo "buổi sẽ bị huỷ" khi backend thật sự huỷ. rows và items cùng thứ tự.
func (s *TeacherLeaveReviewService) markCancelsWithoutSubstitute(ctx context.Context, rows []model.TeacherLeaveRequest, items []dto.TeacherLeaveRequestDTO) error {
	classIDs := make([]uuid.UUID, 0, len(rows))
	for i := range rows {
		if rows[i].Status == model.TeacherLeavePending {
			classIDs = append(classIDs, rows[i].Session.ClassID)
		}
	}
	if len(classIDs) == 0 {
		return nil
	}
	primaries, err := s.repo.PrimaryTeachersByClass(ctx, classIDs)
	if err != nil {
		return fmt.Errorf("load primary teachers: %w", err)
	}
	for i := range rows {
		if rows[i].Status == model.TeacherLeavePending {
			sess := rows[i].Session
			items[i].CancelsSessionWithoutSubstitute = leaveRequesterTeaches(sess.SubstituteTeacherID, rows[i].TeacherID, primaries[sess.ClassID])
		}
	}
	return nil
}
