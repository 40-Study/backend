package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var (
	// ErrScheduleDateMismatch: ngày không phải một lần dạy của lịch lặp (sai thứ, ngoài hiệu lực hoặc lịch đã tắt). 400.
	ErrScheduleDateMismatch = apperr.BadRequestCode("SCHEDULE_DATE_MISMATCH", "Ngày này không thuộc lịch lặp đã chọn.")
	// ErrScheduleOccurrenceCancelled: buổi của ngày đó đã bị huỷ có chủ ý, không tạo lại. 409.
	ErrScheduleOccurrenceCancelled = apperr.ConflictCode("SESSION_OCCURRENCE_CANCELLED", "Buổi của ngày này đã bị huỷ.")
)

// CreateSessionFromSchedule biến MỘT ngày dự kiến của lịch lặp thành buổi học thật (giờ lấy từ lịch, đổi giờ bằng sửa buổi).
// Idempotent theo (lịch, ngày): gọi lại trả buổi đã có với created=false, kể cả khi hai request chạy đồng thời.
func (s *ScheduleService) CreateSessionFromSchedule(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateSessionFromScheduleDTO) (*dto.ClassSessionResponseDTO, bool, error) {
	if err := s.requireClassWrite(ctx, actorID, isAdmin, classID); err != nil {
		return nil, false, err
	}
	scheduleID, err := uuid.Parse(req.ScheduleID)
	if err != nil {
		return nil, false, apperr.BadRequest("invalid schedule_id")
	}
	date, err := time.Parse("2006-01-02", req.Date)
	if err != nil {
		return nil, false, apperr.BadRequest("invalid date format, use YYYY-MM-DD")
	}
	schedule, err := s.scheduleClass(ctx, scheduleID)
	if err != nil {
		return nil, false, err
	}
	// Lịch của lớp khác không được dùng qua URL lớp mình: coi như không tồn tại.
	if schedule.ClassID != classID {
		return nil, false, ErrScheduleNotFound
	}
	if !scheduleCoversDate(schedule, date) {
		return nil, false, ErrScheduleDateMismatch
	}

	session := &model.ClassSession{
		ClassID:    classID,
		ScheduleID: &schedule.ID,
		Date:       date,
		StartTime:  schedule.StartTime,
		EndTime:    schedule.EndTime,
		Status:     model.SessionScheduled,
	}
	// beforeCreate chạy trong transaction giữ khoá của lớp; kiểm giờ dùng kết nối riêng của pool nên không thấy dòng chưa commit của
	// chính transaction này, đủ vì khoá đã loại các lần tạo từ lịch lặp khác của lớp.
	got, created, err := s.repo.CreateScheduleOccurrence(ctx, session, func() error {
		return s.ensureSessionSlotFree(ctx, classID, date, session.StartTime, session.EndTime, nil)
	})
	if err != nil {
		return nil, false, err
	}
	if got.Status == model.SessionCancelled {
		return nil, false, ErrScheduleOccurrenceCancelled
	}
	if created {
		s.scheduleSessionReminder(ctx, got, classID)
	}
	s.invalidateSessionCache(ctx, classID)
	out, err := s.sessionResponse(ctx, got)
	return out, created, err
}

// scheduleCoversDate: lịch còn bật và date đúng thứ, nằm trong [effective_from, effective_until].
func scheduleCoversDate(sch *model.ClassSchedule, date time.Time) bool {
	if !sch.IsActive || int(date.Weekday()) != sch.DayOfWeek {
		return false
	}
	day := date.Format("2006-01-02")
	if day < sch.EffectiveFrom.Format("2006-01-02") {
		return false
	}
	return sch.EffectiveUntil == nil || day <= sch.EffectiveUntil.Format("2006-01-02")
}
