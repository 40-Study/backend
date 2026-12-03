package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// effectiveSessionStatus: trạng thái buổi học tính TẠI LÚC ĐỌC từ giờ (giờ Việt Nam), SSOT cho mọi phản hồi (chi tiết, danh
// sách buổi của lớp, thời khoá biểu), thay vì tin cột status vốn chỉ đổi khi ai đó bấm hoàn tất bằng tay. Buổi đã huỷ hoặc
// đã hoàn tất giữ nguyên; còn lại: từ đúng giờ kết thúc là completed, từ giờ bắt đầu tới trước giờ kết thúc là in_progress,
// trước giờ bắt đầu giữ trạng thái đã lưu. Giờ hỏng (không đọc được) thì giữ trạng thái đã lưu, không bịa mốc giờ.
// Không có tác vụ nền nào ghi lại cột status: đọc luôn tính lại nên không có độ trễ.
func effectiveSessionStatus(sess *model.ClassSession, now time.Time) model.ClassSessionStatus {
	if sess.Status == model.SessionCancelled || sess.Status == model.SessionCompleted {
		return sess.Status
	}
	end, err := sess.EndTime.On(sess.Date, sessionDayZone)
	if err != nil {
		return sess.Status
	}
	if !now.Before(end) {
		return model.SessionCompleted
	}
	start, err := sess.StartTime.On(sess.Date, sessionDayZone)
	if err == nil && !now.Before(start) {
		return model.SessionInProgress
	}
	return sess.Status
}

// attachAttendanceProgress điền student_count/attendance_count/attendance_complete cho các buổi bằng một truy vấn gộp.
func (s *ScheduleService) attachAttendanceProgress(ctx context.Context, items ...*dto.ClassSessionResponseDTO) error {
	if len(items) == 0 {
		return nil
	}
	sessionIDs := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		sessionIDs = append(sessionIDs, it.ID)
	}
	progress, err := s.repo.GetSessionAttendanceProgress(ctx, sessionIDs)
	if err != nil {
		return err
	}
	for _, it := range items {
		p := progress[it.ID]
		it.StudentCount, it.AttendanceCount = p.StudentCount, p.AttendanceCount
		it.AttendanceComplete = p.StudentCount > 0 && p.AttendanceCount >= p.StudentCount
	}
	return nil
}

// sessionResponse: DTO của một buổi kèm tiến độ điểm danh (dùng cho các phản hồi một buổi).
func (s *ScheduleService) sessionResponse(ctx context.Context, sess *model.ClassSession) (*dto.ClassSessionResponseDTO, error) {
	out := s.mapSessionToDTO(sess)
	if err := s.attachAttendanceProgress(ctx, out); err != nil {
		return nil, err
	}
	if err := s.attachSessionLessons(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// sessionLiveRoom: phòng live của buổi (cần Preload("LivestreamSession")) và trạng thái hiệu lực của phòng. Phòng đã xoá
// mềm (GORM không nạp) hoặc buổi chưa có phòng: cả hai vắng.
func sessionLiveRoom(sess *model.ClassSession, now time.Time) (*uuid.UUID, *string) {
	if sess.LivestreamSession == nil {
		return nil, nil
	}
	id, status := sess.LivestreamSession.ID, string(sess.LivestreamSession.EffectiveStatus(now))
	return &id, &status
}
