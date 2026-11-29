package service

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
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

const (
	// attendanceNoticeWorkers: số đợt gửi thông báo điểm danh hàng loạt chạy nền cùng lúc trên một tiến trình. Mỗi đợt tự
	// tuần tự từng học sinh; 4 đợt song song đủ cho vài lớp điểm danh cùng giờ mà không dồn hàng trăm truy vấn vào pool DB.
	attendanceNoticeWorkers = 4
	// attendanceNoticeTimeout: một đợt gửi (cả lớp) tối đa 2 phút, quá thì bỏ phần còn lại (đã log từng lỗi).
	attendanceNoticeTimeout = 2 * time.Minute
)

var (
	attendanceNoticeSlots = make(chan struct{}, attendanceNoticeWorkers)
	// attendanceNoticeWG: test đợi các đợt nền xong (waitAttendanceNotices) trước khi đọc bảng notifications.
	attendanceNoticeWG sync.WaitGroup
)

// notifyParentsOfAttendanceAsync (BulkMarkAttendance): gửi thông báo PH ở nền để thời gian phản hồi không tăng theo số
// học sinh. KHÔNG dùng ctx của request: fasthttp tái sử dụng RequestCtx sau khi trả response. Lỗi chỉ log (NotifyAttendance
// đã nuốt lỗi), panic được SafeGo bắt.
func (s *ScheduleService) notifyParentsOfAttendanceAsync(atts []model.SessionAttendance) {
	if s.parentNotice == nil || len(atts) == 0 {
		return
	}
	batch := append([]model.SessionAttendance(nil), atts...) // bản sao: caller còn dùng slice gốc để dựng response
	attendanceNoticeWG.Add(1)
	utils.SafeGo(func() {
		defer attendanceNoticeWG.Done()
		attendanceNoticeSlots <- struct{}{}
		defer func() { <-attendanceNoticeSlots }()
		ctx, cancel := context.WithTimeout(context.Background(), attendanceNoticeTimeout)
		defer cancel()
		for i := range batch {
			if ctx.Err() != nil {
				return
			}
			s.notifyParentsOfAttendance(ctx, &batch[i], "")
		}
	})
}
