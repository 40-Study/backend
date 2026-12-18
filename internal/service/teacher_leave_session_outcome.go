package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// deriveLeaveSessionOutcome: điều đã xảy ra với buổi của một đơn đã duyệt, suy ra từ trạng thái hiện tại thay vì lưu cột riêng
// (nên không thể lệch với buổi). Rỗng khi đơn chưa duyệt. r.Session phải đã được nạp.
//   - buổi đang ở trạng thái huỷ: session_cancelled (huỷ lúc duyệt, hoặc huỷ sau đó, buổi đều không còn diễn ra);
//   - đơn có người dạy thay (người duyệt chọn hoặc người xin nghỉ đề xuất, đã gán lúc duyệt): substitute_assigned;
//   - còn lại: session_unchanged (trợ giảng nghỉ, hoặc đơn duyệt trước khi có luật huỷ buổi).
func deriveLeaveSessionOutcome(r *model.TeacherLeaveRequest) string {
	if r.Status != model.TeacherLeaveApproved {
		return ""
	}
	switch {
	case r.Session.Status == model.SessionCancelled:
		return dto.LeaveOutcomeSessionCancelled
	case r.SubstituteTeacherID != nil:
		return dto.LeaveOutcomeSubstituteAssigned
	default:
		return dto.LeaveOutcomeSessionUnchanged
	}
}

// fillMakeupDates điền MakeupSessionDate cho các đơn có buổi bị huỷ. rows và items cùng thứ tự; một truy vấn cho cả trang.
func (s *TeacherLeaveRequestService) fillMakeupDates(ctx context.Context, rows []model.TeacherLeaveRequest, items []dto.TeacherLeaveRequestDTO) error {
	ids := make([]uuid.UUID, 0, len(rows))
	for i := range rows {
		if items[i].SessionOutcome == dto.LeaveOutcomeSessionCancelled {
			ids = append(ids, rows[i].SessionID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	dates, err := s.repo.MakeupDates(ctx, ids)
	if err != nil {
		return fmt.Errorf("load makeup sessions: %w", err)
	}
	for i := range rows {
		if d, ok := dates[rows[i].SessionID]; ok && items[i].SessionOutcome == dto.LeaveOutcomeSessionCancelled {
			day := d.Format("2006-01-02")
			items[i].MakeupSessionDate = &day
		}
	}
	return nil
}
