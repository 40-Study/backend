package service

// schedule_plan_confirm.go: xác nhận lịch (POST /api/classes/:classId/schedule-plan). Xem mô tả đầu schedule_proposal.go.

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// plannedSession: một buổi đã kiểm của bản xác nhận.
type plannedSession struct {
	date       time.Time
	start, end model.TimeOfDay
	lessonID   *uuid.UUID
	room       string
}

// parsePlannedSessions kiểm ngày/giờ từng buổi (không trước hôm nay, không trước ngày bắt đầu, giờ kết thúc sau giờ bắt đầu) và
// không cho hai buổi trong bản xác nhận trùng giờ nhau. Trả theo thứ tự thời gian.
func parsePlannedSessions(in []dto.ConfirmSessionDTO, start, today time.Time) ([]plannedSession, error) {
	out := make([]plannedSession, 0, len(in))
	for i, raw := range in {
		date, err := time.Parse(dateLayout, raw.Date)
		if err != nil {
			return nil, apperr.BadRequest(fmt.Sprintf("sessions[%d].date: invalid date format, use YYYY-MM-DD", i))
		}
		if date.Before(today) || date.Before(start) {
			return nil, ErrScheduleStartInPast
		}
		st, err := parseClockField("start_time", raw.StartTime)
		if err != nil {
			return nil, err
		}
		en, err := parseClockField("end_time", raw.EndTime)
		if err != nil {
			return nil, err
		}
		if en <= st {
			return nil, ErrSessionTimeOrder
		}
		out = append(out, plannedSession{date: date, start: st, end: en, lessonID: raw.LessonID, room: raw.Room})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].date.Equal(out[j].date) {
			return out[i].date.Before(out[j].date)
		}
		return out[i].start < out[j].start
	})
	for i := 1; i < len(out); i++ {
		if out[i].date.Equal(out[i-1].date) && out[i].start < out[i-1].end {
			return nil, ErrSessionOverlap
		}
	}
	return out, nil
}

// ConfirmSchedulePlan lưu lịch tuần và sinh các buổi của bản xác nhận trong một transaction: lỗi ở bất kỳ buổi nào (trùng giờ với
// lớp/giảng viên khác, bài không thuộc khoá) thì không lưu gì. Lớp phải chưa có lịch tuần đang hoạt động hay buổi sắp tới.
func (s *ScheduleService) ConfirmSchedulePlan(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.ConfirmSchedulePlanDTO) (*dto.ConfirmSchedulePlanResultDTO, error) {
	if err := s.requireClassWrite(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	class, err := s.classRepo.GetByID(ctx, classID)
	if err != nil {
		return nil, err
	}
	if class == nil {
		return nil, ErrClassNotFound
	}
	if class.CourseID != nil {
		if err := ensureCourseAcceptsClasses(ctx, s.courseRepo, *class.CourseID); err != nil {
			return nil, err
		}
	}
	start, err := time.Parse(dateLayout, req.StartDate)
	if err != nil {
		return nil, apperr.BadRequest("invalid start_date format, use YYYY-MM-DD")
	}
	today := ictToday(time.Now())
	if start.Before(today) {
		return nil, ErrScheduleStartInPast
	}
	slots, err := parseWeeklySlots(req.Slots)
	if err != nil {
		return nil, err
	}
	planned, err := parsePlannedSessions(req.Sessions, start, today)
	if err != nil {
		return nil, err
	}
	lessonIDs := make([]uuid.UUID, 0, len(planned))
	for _, p := range planned {
		if p.lessonID != nil {
			lessonIDs = append(lessonIDs, *p.lessonID)
		}
	}
	if len(lessonIDs) > 0 && class.CourseID == nil {
		return nil, ErrSessionLessonNotInCourse
	}
	var courseID uuid.UUID
	if class.CourseID != nil {
		courseID = *class.CourseID
	}
	refs, err := s.lessonRefsOf(ctx, courseID, lessonIDs)
	if err != nil {
		return nil, err
	}

	end := planned[len(planned)-1].date
	schedules := make([]model.ClassSchedule, 0, len(slots))
	sessions := make([]model.ClassSession, 0, len(planned))
	err = s.repo.RunInClassSessionLock(ctx, classID, func(txCtx context.Context) error {
		exists, err := s.repo.ClassHasSchedulePlan(txCtx, classID, today)
		if err != nil {
			return err
		}
		if exists {
			return ErrClassScheduleExists
		}
		for _, sl := range slots {
			sch := model.ClassSchedule{ClassID: classID, DayOfWeek: sl.day, StartTime: sl.start, EndTime: sl.end, IsActive: true,
				EffectiveFrom: start, EffectiveUntil: &end}
			if sl.room != "" {
				room := sl.room
				sch.Room = &room
			}
			if err := s.repo.CreateScheduleInTx(txCtx, &sch); err != nil {
				return err
			}
			schedules = append(schedules, sch)
		}
		for i, p := range planned {
			if err := s.ensureSessionSlotFree(txCtx, classID, p.date, p.start, p.end, nil); err != nil {
				return fmt.Errorf("sessions[%d] %s %s: %w", i, p.date.Format(dateLayout), p.start, err)
			}
			sess := model.ClassSession{ClassID: classID, Date: p.date, StartTime: p.start, EndTime: p.end, Status: model.SessionScheduled}
			for j := range schedules { // buổi đúng khung của lịch tuần thì thuộc lịch đó
				if schedules[j].DayOfWeek == int(p.date.Weekday()) && schedules[j].StartTime == p.start && schedules[j].EndTime == p.end {
					sess.ScheduleID = &schedules[j].ID
					break
				}
			}
			if p.lessonID != nil {
				ref := refs[*p.lessonID]
				lessonID, sectionID := ref.ID, ref.SectionID
				sess.LessonID, sess.SectionID = &lessonID, &sectionID
			}
			if err := s.repo.CreateNumberedSessionInTx(txCtx, &sess); err != nil {
				return err
			}
			sessions = append(sessions, sess)
		}
		return s.repo.SetClassDates(txCtx, classID, planned[0].date, end)
	})
	if err != nil {
		return nil, err
	}

	for i := range sessions {
		s.scheduleSessionReminder(ctx, &sessions[i], classID)
	}
	s.invalidateScheduleCache(ctx, classID)
	s.invalidateSessionCache(ctx, classID)

	out := &dto.ConfirmSchedulePlanResultDTO{ClassID: classID, StartDate: planned[0].date.Format(dateLayout), EndDate: end.Format(dateLayout),
		SessionCount: len(sessions), Schedules: make([]dto.ClassScheduleResponseDTO, 0, len(schedules)),
		Sessions: make([]dto.ClassSessionResponseDTO, 0, len(sessions))}
	for i := range schedules {
		out.Schedules = append(out.Schedules, *s.mapScheduleToDTO(&schedules[i]))
	}
	items := make([]*dto.ClassSessionResponseDTO, 0, len(sessions))
	for i := range sessions {
		out.Sessions = append(out.Sessions, *s.mapSessionToDTO(&sessions[i]))
	}
	for i := range out.Sessions {
		items = append(items, &out.Sessions[i])
	}
	if err := s.attachSessionLessons(ctx, items...); err != nil {
		return nil, err
	}
	if err := s.attachAttendanceProgress(ctx, items...); err != nil {
		return nil, err
	}
	return out, nil
}

// attachSessionLessons điền lesson_title cho các buổi có bài (một truy vấn).
func (s *ScheduleService) attachSessionLessons(ctx context.Context, items ...*dto.ClassSessionResponseDTO) error {
	ids := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		if it.LessonID != nil {
			ids = append(ids, *it.LessonID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	refs, err := s.repo.LessonRefs(ctx, ids)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.LessonID == nil {
			continue
		}
		if ref, ok := refs[*it.LessonID]; ok {
			title := ref.Title
			it.LessonTitle = &title
		}
	}
	return nil
}
