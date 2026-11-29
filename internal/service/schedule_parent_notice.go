package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// attendanceNoticeSender: phần ParentActivityNotifier mà ScheduleService cần (lane BE-TRACK, contract C1 child_absent/late).
type attendanceNoticeSender interface {
	NotifyAttendance(ctx context.Context, childID, sessionID uuid.UUID, status model.AttendanceStatus, lateMinutes int)
}

// WithParentNotifier gắn đường báo phụ huynh khi điểm danh ghi absent/late. Setter (như WithAuthorizer) để không đổi chữ ký
// NewScheduleService mà nhiều test đang gọi; chưa gắn thì không gửi gì.
func (s *ScheduleService) WithParentNotifier(n attendanceNoticeSender) *ScheduleService {
	s.parentNotice = n
	return s
}

// notifyParentsOfAttendance: gọi SAU khi ghi DB thành công. prev = trạng thái trước khi sửa ("" khi tạo mới): sửa ghi chú của
// một bản ghi đã absent không được bắn lại thông báo.
func (s *ScheduleService) notifyParentsOfAttendance(ctx context.Context, att *model.SessionAttendance, prev model.AttendanceStatus) {
	if s.parentNotice == nil || att == nil || att.Status == prev {
		return
	}
	s.parentNotice.NotifyAttendance(ctx, att.StudentID, att.SessionID, att.Status, att.LateMinutes)
}
