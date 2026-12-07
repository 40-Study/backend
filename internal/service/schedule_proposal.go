package service

// schedule_proposal.go: lịch lớp theo khung chương trình.
//   - Đề xuất (ProposeSchedule): ngày bắt đầu + lịch tuần -> số buổi = ceil(số bài / số bài mỗi buổi), buổi N dạy bài N theo thứ tự
//     chương/bài (display_order), ngày kết thúc = ngày buổi cuối. Không lưu gì. Không tính ngày nghỉ lễ: giảng viên sửa ở bước xác nhận.
//   - Xác nhận (ConfirmSchedulePlan): bản đề xuất (giảng viên có thể đã sửa ngày, giờ, bài) -> lưu lịch tuần + sinh đúng các buổi đó
//     trong MỘT transaction, dưới khoá tạo buổi của lớp. Chỉ người quản lý lớp (giảng viên lớp, chủ khoá, người tạo, admin).

import (
	"context"
	"net/http"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const maxProposalSessions = 500

var (
	// ErrProposalTarget: phải gửi đúng một trong class_id / course_id. 400.
	ErrProposalTarget = apperr.BadRequestCode("SCHEDULE_PROPOSAL_TARGET", "Gửi class_id của lớp hoặc course_id của khoá (chỉ một trong hai).")
	// ErrCourseHasNoLessons: khoá chưa có bài nào để xếp lịch. 422.
	ErrCourseHasNoLessons = &apperr.KnownError{Status: http.StatusUnprocessableEntity, Code: "COURSE_HAS_NO_LESSONS",
		Message: "Khoá học chưa có bài học nào nên chưa đề xuất được lịch."}
	// ErrClassWithoutCourse: lớp không gắn khoá thì không có khung chương trình để đề xuất. 422.
	ErrClassWithoutCourse = &apperr.KnownError{Status: http.StatusUnprocessableEntity, Code: "CLASS_WITHOUT_COURSE",
		Message: "Lớp chưa gắn khoá học nên không đề xuất được lịch theo bài."}
	// ErrClassScheduleExists: lớp đã có lịch tuần đang hoạt động hoặc buổi sắp tới. 409.
	ErrLessonsPerSessionUnsupported = apperr.BadRequestCode("LESSONS_PER_SESSION_UNSUPPORTED",
		"Hiện mỗi buổi học chỉ gắn một bài (lessons_per_session = 1).")
	ErrDuplicateSessionLesson = apperr.BadRequestCode("DUPLICATE_SESSION_LESSON",
		"Một bài học chỉ được gắn cho một buổi trong lịch.")
	ErrClassScheduleExists = apperr.ConflictCode("CLASS_SCHEDULE_EXISTS",
		"Lớp đã có lịch tuần hoặc buổi học sắp tới. Hãy sửa ở tab Lịch thay vì xác nhận lịch mới.")
	// ErrScheduleStartInPast: ngày bắt đầu (hoặc một buổi) trước hôm nay (giờ Việt Nam). 400.
	ErrScheduleStartInPast = apperr.BadRequestCode("SCHEDULE_DATE_IN_PAST", "Ngày học không được trước hôm nay.")
	// ErrScheduleTimeInPast: buổi diễn ra hôm nay nhưng giờ bắt đầu đã qua (giờ Việt Nam). 400.
	ErrScheduleTimeInPast = apperr.BadRequestCode("SCHEDULE_TIME_IN_PAST", "Giờ bắt đầu của buổi học hôm nay đã qua, hãy chọn giờ muộn hơn bây giờ hoặc ngày khác.")
	// ErrSessionLessonNotInCourse: bài gắn vào buổi không thuộc khoá của lớp. 400.
	ErrSessionLessonNotInCourse = apperr.BadRequestCode("LESSON_NOT_IN_COURSE", "Bài học không thuộc khoá của lớp.")
	// ErrWeeklySlotsOverlap: hai khung giờ cùng thứ giao nhau. 400.
	ErrWeeklySlotsOverlap = apperr.BadRequestCode("WEEKLY_SLOTS_OVERLAP", "Hai khung giờ trong cùng một thứ bị trùng nhau.")
	// ErrTooManyProposalSessions: vượt maxProposalSessions buổi. 400.
	ErrTooManyProposalSessions = apperr.BadRequestCode("SCHEDULE_TOO_MANY_SESSIONS", "Lịch có quá nhiều buổi (tối đa 500).")
)

// weeklySlot: khung giờ đã kiểm của lịch tuần.
type weeklySlot struct {
	day        int
	start, end model.TimeOfDay
	room       string
}

// ictToday: hôm nay theo giờ Việt Nam, dạng cột date (nửa đêm UTC).
func ictToday(now time.Time) time.Time {
	n := now.In(sessionDayZone)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

// parseWeeklySlots kiểm giờ từng khung và không cho hai khung cùng thứ giao nhau. Trả theo (thứ, giờ bắt đầu).
func parseWeeklySlots(in []dto.WeeklySlotDTO) ([]weeklySlot, error) {
	slots := make([]weeklySlot, 0, len(in))
	for _, raw := range in {
		if raw.DayOfWeek < 0 || raw.DayOfWeek > 6 {
			return nil, apperr.BadRequestCode("INVALID_DAY_OF_WEEK", "Thứ trong tuần phải từ 0 (Chủ nhật) đến 6 (Thứ bảy).")
		}
		start, err := parseClockField("start_time", raw.StartTime)
		if err != nil {
			return nil, err
		}
		end, err := parseClockField("end_time", raw.EndTime)
		if err != nil {
			return nil, err
		}
		if end <= start {
			return nil, ErrSessionTimeOrder
		}
		slots = append(slots, weeklySlot{day: raw.DayOfWeek, start: start, end: end, room: raw.Room})
	}
	sort.SliceStable(slots, func(i, j int) bool {
		if slots[i].day != slots[j].day {
			return slots[i].day < slots[j].day
		}
		return slots[i].start < slots[j].start
	})
	for i := 1; i < len(slots); i++ {
		if slots[i].day == slots[i-1].day && slots[i].start < slots[i-1].end {
			return nil, ErrWeeklySlotsOverlap
		}
	}
	return slots, nil
}

// slotOccurrence: một lần xuất hiện của khung giờ tuần vào một ngày cụ thể.
type slotOccurrence struct {
	date time.Time
	slot weeklySlot
}

// clockPassedToday: buổi diễn ra vào date với giờ bắt đầu start đã qua lúc now (chỉ có nghĩa khi date là hôm nay giờ Việt Nam).
func clockPassedToday(date time.Time, start model.TimeOfDay, now time.Time) bool {
	return date.Equal(ictToday(now)) && start <= model.TimeOfDay(now.In(sessionDayZone).Format("15:04"))
}

// proposalDates: count buổi đầu tiên của lịch tuần kể từ start (gồm cả start), theo thứ tự thời gian. Khung giờ hôm nay đã qua
// lúc now bị bỏ qua: backend không đề xuất buổi mà bước xác nhận chắc chắn từ chối.
func proposalDates(start time.Time, slots []weeklySlot, count int, now time.Time) []slotOccurrence {
	out := make([]slotOccurrence, 0, count)
	for d := start; len(out) < count; d = d.AddDate(0, 0, 1) {
		for _, sl := range slots { // slots đã theo giờ bắt đầu trong ngày
			if sl.day == int(d.Weekday()) && len(out) < count && !clockPassedToday(d, sl.start, now) {
				out = append(out, slotOccurrence{d, sl})
			}
		}
	}
	return out
}

// proposalCourse: khoá để đề xuất và quyền của người gọi. class_id: người quản lý lớp; course_id: chủ khoá hoặc admin (người tạo
// được lớp vào khoá). Khoá phải là khoá theo lớp.
func (s *ScheduleService) proposalCourse(ctx context.Context, actorID uuid.UUID, isAdmin bool, req dto.ScheduleProposalRequestDTO) (uuid.UUID, error) {
	if (req.ClassID == nil) == (req.CourseID == nil) {
		return uuid.Nil, ErrProposalTarget
	}
	courseID := req.CourseID
	if req.ClassID != nil {
		if err := s.requireClassWrite(ctx, actorID, isAdmin, *req.ClassID); err != nil {
			return uuid.Nil, err
		}
		class, err := s.classRepo.GetByID(ctx, *req.ClassID)
		if err != nil {
			return uuid.Nil, err
		}
		if class == nil {
			return uuid.Nil, ErrClassNotFound
		}
		if class.CourseID == nil {
			return uuid.Nil, ErrClassWithoutCourse
		}
		courseID = class.CourseID
	} else if !isAdmin {
		owner, err := courseInstructorOf(ctx, s.courseRepo, actorID, courseID)
		if err != nil {
			return uuid.Nil, err
		}
		if !owner {
			return uuid.Nil, ErrNotCourseInstructor
		}
	}
	if err := ensureCourseAcceptsClasses(ctx, s.courseRepo, *courseID); err != nil {
		return uuid.Nil, err
	}
	return *courseID, nil
}

// ProposeSchedule: POST /api/schedule-proposals. Không ghi gì.
func (s *ScheduleService) ProposeSchedule(ctx context.Context, actorID uuid.UUID, isAdmin bool, req dto.ScheduleProposalRequestDTO) (*dto.ScheduleProposalDTO, error) {
	courseID, err := s.proposalCourse(ctx, actorID, isAdmin, req)
	if err != nil {
		return nil, err
	}
	start, err := time.Parse(dateLayout, req.StartDate)
	if err != nil {
		return nil, apperr.BadRequest("invalid start_date format, use YYYY-MM-DD")
	}
	if start.Before(ictToday(time.Now())) {
		return nil, ErrScheduleStartInPast
	}
	slots, err := parseWeeklySlots(req.Slots)
	if err != nil {
		return nil, err
	}
	lessons, err := s.repo.CourseLessonsInOrder(ctx, courseID)
	if err != nil {
		return nil, err
	}
	if len(lessons) == 0 {
		return nil, ErrCourseHasNoLessons
	}
	// Mỗi buổi lưu đúng một bài (class_sessions.lesson_id) và huỷ buổi dồn từng bài: chưa hỗ trợ nhiều bài một buổi.
	if req.LessonsPerSession > 1 {
		return nil, ErrLessonsPerSessionUnsupported
	}
	per := 1
	count := (len(lessons) + per - 1) / per
	if count > maxProposalSessions {
		return nil, ErrTooManyProposalSessions
	}
	out := &dto.ScheduleProposalDTO{CourseID: courseID, ClassID: req.ClassID, StartDate: req.StartDate, LessonCount: len(lessons),
		LessonsPerSession: per, SessionCount: count, Slots: make([]dto.WeeklySlotDTO, 0, len(slots))}
	for _, sl := range slots {
		out.Slots = append(out.Slots, dto.WeeklySlotDTO{DayOfWeek: sl.day, StartTime: sl.start.String(), EndTime: sl.end.String(), Room: sl.room})
	}
	for i, at := range proposalDates(start, slots, count, time.Now()) {
		chunk := lessons[i*per : min((i+1)*per, len(lessons))]
		first := chunk[0]
		item := dto.ProposedSessionDTO{SessionNumber: i + 1, Date: at.date.Format(dateLayout), DayOfWeek: at.slot.day,
			StartTime: at.slot.start.String(), EndTime: at.slot.end.String(), Room: at.slot.room,
			LessonID: &first.ID, LessonTitle: &first.Title, SectionID: &first.SectionID, Lessons: make([]dto.ProposedLessonDTO, 0, len(chunk))}
		for _, l := range chunk {
			item.Lessons = append(item.Lessons, dto.ProposedLessonDTO{ID: l.ID, Title: l.Title, SectionID: l.SectionID, SectionTitle: l.SectionTitle})
		}
		// Lớp đã có: trùng buổi của lớp hoặc của giảng viên lớp. Lớp chưa tạo: trùng buổi của người đề xuất (sẽ là giảng viên).
		if req.ClassID != nil {
			item.Conflict, err = s.repo.HasOverlappingSession(ctx, *req.ClassID, at.date, at.slot.start, at.slot.end, nil)
		} else {
			item.Conflict, err = s.repo.TeacherHasOverlappingSession(ctx, actorID, at.date, at.slot.start, at.slot.end)
		}
		if err != nil {
			return nil, err
		}
		out.Sessions = append(out.Sessions, item)
		out.EndDate = item.Date
	}
	return out, nil
}

// lessonRefsOf: bài theo id, mọi bài phải thuộc courseID.
func (s *ScheduleService) lessonRefsOf(ctx context.Context, courseID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]repository.CourseLessonRef, error) {
	refs, err := s.repo.LessonRefs(ctx, ids)
	if err != nil {
		return nil, err
	}
	courses, err := s.repo.LessonCourseIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if c, ok := courses[id]; !ok || c != courseID {
			return nil, ErrSessionLessonNotInCourse
		}
	}
	return refs, nil
}
