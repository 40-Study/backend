package service

// schedule_plan_confirm.go: xác nhận lịch (POST /api/classes/:classId/schedule-plan). Xem mô tả đầu schedule_proposal.go.

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// planRowError: lỗi của một buổi trong bản xác nhận. Body lỗi mang `index` (vị trí trong sessions[] của request) để web tô đúng dòng;
// vẫn khớp errors.Is/As với lỗi gốc.
type planRowError struct {
	known *apperr.KnownError
	cause error
}

func (e *planRowError) Error() string   { return e.known.Message }
func (e *planRowError) Unwrap() []error { return []error{e.known, e.cause} }

// rowFailure gắn vị trí buổi vào lỗi. Lỗi không có mã ổn định (trùng giờ, giờ sai thứ tự) được cho mã để body luôn có `index`.
func rowFailure(index int, err error) error {
	var known *apperr.KnownError
	var k apperr.KnownError
	switch {
	case errors.As(err, &known) && known.Code != "":
		k = *known
	case errors.Is(err, ErrSessionOverlap):
		k = *apperr.ConflictCode("SESSION_OVERLAP", fmt.Sprintf("Buổi thứ %d trùng giờ với một buổi khác của lớp này hoặc của giảng viên lớp.", index+1))
	case errors.Is(err, ErrSessionTimeOrder):
		k = *apperr.BadRequestCode("SESSION_TIME_ORDER", fmt.Sprintf("Buổi thứ %d: giờ kết thúc phải sau giờ bắt đầu.", index+1))
	default:
		return fmt.Errorf("sessions[%d]: %w", index, err)
	}
	fields := map[string]any{}
	for key, v := range k.Fields {
		fields[key] = v
	}
	fields["index"] = index
	k.Fields = fields
	return &planRowError{known: &k, cause: err}
}

// plannedSession: một buổi đã kiểm của bản xác nhận.
type plannedSession struct {
	index      int // vị trí trong sessions[] của request
	date       time.Time
	start, end model.TimeOfDay
	lessonID   *uuid.UUID
	room       string
}

// parsePlannedSessions kiểm ngày/giờ từng buổi (không trước lúc này theo giờ Việt Nam, không trước ngày bắt đầu, giờ kết thúc sau giờ
// bắt đầu), không cho một bài gắn hai buổi và không cho hai buổi trong bản xác nhận trùng giờ nhau. Trả theo thứ tự thời gian.
func parsePlannedSessions(in []dto.ConfirmSessionDTO, start, now time.Time) ([]plannedSession, error) {
	today := ictToday(now)
	out := make([]plannedSession, 0, len(in))
	lessonAt := map[uuid.UUID]bool{}
	for i, raw := range in {
		date, err := time.Parse(dateLayout, raw.Date)
		if err != nil {
			return nil, rowFailure(i, apperr.BadRequestCode("INVALID_DATE", fmt.Sprintf("Buổi thứ %d: ngày không hợp lệ (YYYY-MM-DD).", i+1)))
		}
		st, err := parseClockField("start_time", raw.StartTime)
		if err != nil {
			return nil, rowFailure(i, err)
		}
		en, err := parseClockField("end_time", raw.EndTime)
		if err != nil {
			return nil, rowFailure(i, err)
		}
		if date.Before(today) || date.Before(start) {
			return nil, rowFailure(i, ErrScheduleStartInPast)
		}
		if clockPassedToday(date, st, now) {
			return nil, rowFailure(i, ErrScheduleTimeInPast)
		}
		if en <= st {
			return nil, rowFailure(i, ErrSessionTimeOrder)
		}
		if raw.LessonID != nil {
			if lessonAt[*raw.LessonID] {
				return nil, rowFailure(i, ErrDuplicateSessionLesson)
			}
			lessonAt[*raw.LessonID] = true
		}
		out = append(out, plannedSession{index: i, date: date, start: st, end: en, lessonID: raw.LessonID, room: raw.Room})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].date.Equal(out[j].date) {
			return out[i].date.Before(out[j].date)
		}
		return out[i].start < out[j].start
	})
	for i := 1; i < len(out); i++ {
		if out[i].date.Equal(out[i-1].date) && out[i].start < out[i-1].end {
			return nil, rowFailure(out[i].index, ErrSessionOverlap)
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
	now := time.Now()
	today := ictToday(now)
	if start.Before(today) {
		return nil, ErrScheduleStartInPast
	}
	slots, err := parseWeeklySlots(req.Slots)
	if err != nil {
		return nil, err
	}
	planned, err := parsePlannedSessions(req.Sessions, start, now)
	if err != nil {
		return nil, err
	}
	lessonIDs := make([]uuid.UUID, 0, len(planned))
	for _, p := range planned {
		if p.lessonID != nil {
			lessonIDs = append(lessonIDs, *p.lessonID)
		}
	}
	var courseID uuid.UUID
	if class.CourseID != nil {
		courseID = *class.CourseID
	}
	refs, err := s.lessonRefsOf(ctx, courseID, lessonIDs)
	if errors.Is(err, ErrSessionLessonNotInCourse) {
		return nil, s.foreignLessonRow(ctx, courseID, planned)
	}
	if err != nil {
		return nil, err
	}

	end := planned[len(planned)-1].date
	schedules := make([]model.ClassSchedule, 0, len(slots))
	sessions := make([]model.ClassSession, 0, len(planned))
	// GD1 B1d: buổi của kế hoạch dùng phòng mặc định của lớp; trùng phòng với lớp khác làm hỏng lần xác nhận như trùng giờ.
	roomCls, err := s.roomClass(ctx, classID, false)
	if err != nil {
		return nil, err
	}
	err = s.repo.RunInClassSessionLock(ctx, classID, func(txCtx context.Context) error {
		busyRoom, err := roomBusySlotsFor(txCtx, s.rooms, roomCls, planned[0].date, end)
		if err != nil {
			return err
		}
		exists, err := s.repo.ClassHasSchedulePlan(txCtx, classID, today)
		if err != nil {
			return err
		}
		if exists {
			return ErrClassScheduleExists
		}
		for _, sl := range slots {
			// Materialized: mọi buổi của lịch đã có sẵn bên dưới; ngày lặp không có buổi (buổi đã dời) không phải buổi học.
			sch := model.ClassSchedule{ClassID: classID, DayOfWeek: sl.day, StartTime: sl.start, EndTime: sl.end, IsActive: true,
				Materialized: true, EffectiveFrom: start, EffectiveUntil: &end}
			if sl.room != "" {
				room := sl.room
				sch.Room = &room
			}
			if err := s.repo.CreateScheduleInTx(txCtx, &sch); err != nil {
				return err
			}
			schedules = append(schedules, sch)
		}
		for _, p := range planned {
			if err := s.ensureSessionSlotFree(txCtx, classID, p.date, p.start, p.end, nil); err != nil {
				return rowFailure(p.index, err)
			}
			if other := firstBusySlot(busyRoom, p.date, p.start, p.end); other != uuid.Nil {
				return rowFailure(p.index, roomBusy(txCtx, s.rooms, *roomCls.RoomID, other))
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

// foreignLessonRow: lỗi LESSON_NOT_IN_COURSE kèm vị trí buổi đầu tiên (theo request) gắn bài không thuộc khoá của lớp.
func (s *ScheduleService) foreignLessonRow(ctx context.Context, courseID uuid.UUID, planned []plannedSession) error {
	ids := make([]uuid.UUID, 0, len(planned))
	for _, p := range planned {
		if p.lessonID != nil {
			ids = append(ids, *p.lessonID)
		}
	}
	courses, err := s.repo.LessonCourseIDs(ctx, ids)
	if err != nil {
		return err
	}
	bad := -1
	for _, p := range planned {
		if p.lessonID == nil {
			continue
		}
		if c, ok := courses[*p.lessonID]; (!ok || c != courseID) && (bad < 0 || p.index < bad) {
			bad = p.index
		}
	}
	if bad < 0 {
		return ErrSessionLessonNotInCourse
	}
	return rowFailure(bad, ErrSessionLessonNotInCourse)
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
			// section_id lấy theo bài hiện tại (bài có thể đã chuyển chương sau khi lập lịch), không theo giá trị đã lưu.
			title, section := ref.Title, ref.SectionID
			it.LessonTitle, it.SectionID = &title, &section
		}
	}
	return nil
}

// materializedGapOccurrences: với lịch tuần của "Xác nhận lịch" (materialized), mọi buổi đã có sẵn nên ngày lặp trong [from, to] (và
// trong hiệu lực của lịch) KHÔNG có buổi chưa huỷ mang schedule_id đó (buổi đã dời ngày/giờ, khung bị bỏ qua khi tìm buổi bù) được báo
// như ngày đã bỏ, để thời khoá biểu không vẽ buổi "ma" từ lịch lặp.
func (s *ScheduleService) materializedGapOccurrences(ctx context.Context, classIDs []uuid.UUID, from, to time.Time) ([]dto.TimetableOccurrenceDTO, error) {
	schedules, err := s.repo.MaterializedSchedules(ctx, classIDs)
	if err != nil || len(schedules) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(schedules))
	for _, sch := range schedules {
		ids = append(ids, sch.ID)
	}
	fromDay := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	toDay := time.Date(to.Year(), to.Month(), to.Day(), 0, 0, 0, 0, time.UTC)
	held, err := s.repo.ActiveSessionDatesBySchedule(ctx, ids, fromDay.Format(dateLayout), toDay.Format(dateLayout))
	if err != nil {
		return nil, err
	}
	var out []dto.TimetableOccurrenceDTO
	for _, sch := range schedules {
		for d := fromDay; !d.After(toDay); d = d.AddDate(0, 0, 1) {
			if int(d.Weekday()) != sch.DayOfWeek || d.Before(sch.EffectiveFrom) || (sch.EffectiveUntil != nil && d.After(*sch.EffectiveUntil)) {
				continue
			}
			if day := d.Format(dateLayout); !held[sch.ID][day] {
				out = append(out, dto.TimetableOccurrenceDTO{ScheduleID: sch.ID, Date: day})
			}
		}
	}
	return out, nil
}
