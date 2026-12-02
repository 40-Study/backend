package service

// schedule_session_cancel_shift.go: huỷ một buổi của lớp theo khung chương trình.
//   - Buổi huỷ có bài: bài của buổi huỷ và của mọi buổi có bài phía sau dồn sang buổi có bài kế tiếp; bài cuối cùng sang một buổi bù
//     thêm ở cuối lịch (khung giờ tuần kế tiếp còn trống sau buổi cuối, theo lịch tuần của lớp; lớp không có lịch tuần thì cùng thứ và giờ
//     với buổi cuối, tuần sau). Ngày kết thúc của lớp và hạn của lịch tuần lùi theo buổi bù.
//   - Buổi không gắn bài: chỉ huỷ như trước.
//   - Huỷ, dồn bài, thêm buổi bù nằm trong MỘT transaction dưới khoá tạo buổi của lớp. Sau khi lưu: báo in-app cho giảng viên lớp và học
//     viên đang học (trừ người vừa huỷ).
// Mở lại một buổi đã huỷ không dồn bài ngược lại.

import (
	"context"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// makeupSearchDays: tìm khung trống cho buổi bù trong chừng này ngày sau buổi cuối.
const makeupSearchDays = 182

// ErrMakeupSlotNotFound: không tìm được khung giờ trống cho buổi bù. 409; buổi chưa bị huỷ.
var ErrMakeupSlotNotFound = apperr.ConflictCode("MAKEUP_SLOT_NOT_FOUND",
	"Không tìm được khung giờ trống cho buổi bù trong 6 tháng tới. Buổi chưa bị huỷ.")

// sessionChangeNotifier: gửi thông báo in-app (NotificationService).
type sessionChangeNotifier interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

// WithSessionNotifier gắn nơi gửi thông báo đổi lịch (huỷ buổi, buổi bù).
func (s *ScheduleService) WithSessionNotifier(n sessionChangeNotifier) *ScheduleService {
	s.sessionNotice = n
	return s
}

// cancelWithLessonShift lưu buổi đã đánh dấu huỷ (session đã mang mọi thay đổi khác của request) rồi dồn bài + thêm buổi bù.
func (s *ScheduleService) cancelWithLessonShift(ctx context.Context, session *model.ClassSession, actorID uuid.UUID) (*dto.SessionCancelResultDTO, error) {
	result := &dto.SessionCancelResultDTO{CancelledSessionID: session.ID}
	var makeup *model.ClassSession
	var classEnd *time.Time
	err := s.repo.RunInClassSessionLock(ctx, session.ClassID, func(txCtx context.Context) error {
		if err := s.repo.SaveSessionInTx(txCtx, session); err != nil {
			return err
		}
		if session.LessonID == nil {
			return nil
		}
		later, err := s.repo.LessonSessionsAfter(txCtx, session.ClassID, session.Date, session.StartTime, session.ID)
		if err != nil {
			return err
		}
		lesson, section := session.LessonID, session.SectionID
		for i := range later {
			next, nextSection := later[i].LessonID, later[i].SectionID
			if err := s.repo.SetSessionLesson(txCtx, later[i].ID, lesson, section); err != nil {
				return err
			}
			lesson, section = next, nextSection
		}
		result.ShiftedSessions = len(later)
		m, err := s.makeupSession(txCtx, session)
		if err != nil {
			return err
		}
		m.LessonID, m.SectionID = lesson, section
		note := fmt.Sprintf("Buổi bù cho buổi %d ngày %s", session.SessionNumber, session.Date.Format("02/01/2006"))
		m.Notes = &note
		if err := s.repo.CreateNumberedSessionInTx(txCtx, m); err != nil {
			return err
		}
		if err := s.repo.ExtendClassPlanTo(txCtx, session.ClassID, m.Date); err != nil {
			return err
		}
		makeup, classEnd = m, &m.Date
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.invalidateScheduleCache(ctx, session.ClassID)
	s.invalidateSessionCache(ctx, session.ClassID)
	if makeup != nil {
		s.scheduleSessionReminder(ctx, makeup, session.ClassID)
		out, err := s.sessionResponse(ctx, makeup)
		if err != nil {
			return nil, err
		}
		result.MakeupSession = out
		end := classEnd.Format(dateLayout)
		result.ClassEndDate = &end
	}
	s.notifySessionCancelled(ctx, session, makeup, actorID)
	return result, nil
}

// makeupSession: buổi bù ở khung trống đầu tiên sau buổi chưa huỷ muộn nhất của lớp (hoặc sau buổi vừa huỷ nếu không còn buổi nào).
func (s *ScheduleService) makeupSession(txCtx context.Context, cancelled *model.ClassSession) (*model.ClassSession, error) {
	base := cancelled
	last, err := s.repo.LastActiveSession(txCtx, cancelled.ClassID)
	if err != nil {
		return nil, err
	}
	if last != nil {
		base = last
	}
	all, err := s.repo.GetSchedulesByClassID(txCtx, cancelled.ClassID)
	if err != nil {
		return nil, err
	}
	schedules := make([]model.ClassSchedule, 0, len(all))
	for _, sch := range all {
		if sch.IsActive {
			schedules = append(schedules, sch)
		}
	}
	sort.SliceStable(schedules, func(i, j int) bool { return schedules[i].StartTime < schedules[j].StartTime })
	free := func(d time.Time, start, end model.TimeOfDay) (bool, error) {
		busy, err := s.repo.HasOverlappingSession(txCtx, cancelled.ClassID, d, start, end, nil)
		return !busy, err
	}
	if len(schedules) == 0 { // lớp không có lịch tuần: cùng thứ, cùng giờ với buổi cuối, các tuần sau
		for d := base.Date.AddDate(0, 0, 7); !d.After(base.Date.AddDate(0, 0, makeupSearchDays)); d = d.AddDate(0, 0, 7) {
			ok, err := free(d, base.StartTime, base.EndTime)
			if err != nil {
				return nil, err
			}
			if ok {
				return &model.ClassSession{ClassID: cancelled.ClassID, Date: d, StartTime: base.StartTime, EndTime: base.EndTime, Status: model.SessionScheduled}, nil
			}
		}
		return nil, ErrMakeupSlotNotFound
	}
	for d := base.Date; !d.After(base.Date.AddDate(0, 0, makeupSearchDays)); d = d.AddDate(0, 0, 1) {
		for i := range schedules {
			sch := &schedules[i]
			if sch.DayOfWeek != int(d.Weekday()) || d.Before(sch.EffectiveFrom) || (d.Equal(base.Date) && sch.StartTime < base.EndTime) {
				continue
			}
			skipped, err := s.repo.CancelledOccurrenceExists(txCtx, sch.ID, d)
			if err != nil {
				return nil, err
			}
			if skipped {
				continue
			}
			ok, err := free(d, sch.StartTime, sch.EndTime)
			if err != nil {
				return nil, err
			}
			if ok {
				id := sch.ID
				return &model.ClassSession{ClassID: cancelled.ClassID, ScheduleID: &id, Date: d, StartTime: sch.StartTime, EndTime: sch.EndTime, Status: model.SessionScheduled}, nil
			}
		}
	}
	return nil, ErrMakeupSlotNotFound
}

// notifySessionCancelled: thông báo in-app cho giảng viên lớp và học viên đang học, trừ người vừa huỷ. Lỗi chỉ log: buổi đã huỷ xong.
func (s *ScheduleService) notifySessionCancelled(ctx context.Context, session *model.ClassSession, makeup *model.ClassSession, actorID uuid.UUID) {
	if s.sessionNotice == nil {
		return
	}
	teachers, students, err := s.repo.ClassAudience(ctx, session.ClassID)
	if err != nil {
		log.Printf("[schedule] không lấy được người nhận thông báo huỷ buổi %s: %v", session.ID, err)
		return
	}
	className := session.Class.Name
	if className == "" {
		if c, err := s.classRepo.GetByID(ctx, session.ClassID); err == nil && c != nil {
			className = c.Name
		}
	}
	content := fmt.Sprintf("Lớp %s: buổi %d ngày %s lúc %s đã huỷ.", className, session.SessionNumber,
		session.Date.Format("02/01/2006"), session.StartTime.String())
	if session.CancelReason != nil && *session.CancelReason != "" {
		content += " Lý do: " + *session.CancelReason + "."
	}
	if makeup != nil {
		content += fmt.Sprintf(" Bài học dồn sang buổi sau; thêm buổi bù ngày %s lúc %s.", makeup.Date.Format("02/01/2006"), makeup.StartTime.String())
	}
	send := func(users []uuid.UUID, refType string) {
		ids := make([]uuid.UUID, 0, len(users))
		for _, u := range users {
			if u != actorID {
				ids = append(ids, u)
			}
		}
		if len(ids) == 0 {
			return
		}
		ref := refType
		if err := s.sessionNotice.SendNotification(dto.CreateNotificationDTO{Title: "Buổi học đã huỷ", Content: content,
			NotificationType: "lesson_reminder", ReferenceType: &ref, ReferenceID: &session.ClassID, UserIDs: ids}); err != nil {
			log.Printf("[schedule] gửi thông báo huỷ buổi %s (%s) lỗi: %v", session.ID, refType, err)
		}
	}
	send(teachers, "teacher_schedule")
	send(students, "student_schedule")
}
