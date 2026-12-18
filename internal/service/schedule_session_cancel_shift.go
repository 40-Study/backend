package service

// schedule_session_cancel_shift.go: huỷ một buổi của lớp theo khung chương trình.
//   - Buổi huỷ có bài: bài của buổi huỷ và của mọi buổi có bài phía sau dồn sang buổi có bài kế tiếp; bài cuối cùng sang một buổi bù
//     thêm ở cuối lịch (khung giờ tuần kế tiếp còn trống sau buổi cuối, theo lịch tuần của lớp; lớp không có lịch tuần thì cùng thứ và giờ
//     với buổi cuối, tuần sau). Ngày kết thúc của lớp và hạn của lịch tuần lùi theo buổi bù.
//   - Buổi không gắn bài: chỉ huỷ như trước.
//   - Huỷ, dồn bài, thêm buổi bù nằm trong MỘT transaction dưới khoá tạo buổi của lớp. Sau khi lưu: báo in-app cho giảng viên lớp,
//     giảng viên dạy thay, học viên đang học và phụ huynh của họ (trừ người vừa huỷ).
// Buổi huỷ không giữ bài (bài đã dời đi). Buổi đã huỷ có buổi bù không mở lại được (ErrReopenShiftedSession).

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

// ErrReopenShiftedSession: buổi đã huỷ mà bài đã dồn sang buổi sau (có buổi bù) thì không mở lại được; xếp buổi mới thay vì mở lại.
var ErrReopenShiftedSession = apperr.ConflictCode("SESSION_LESSONS_SHIFTED",
	"Buổi này đã huỷ và bài học đã dồn sang các buổi sau kèm buổi bù, nên không mở lại được. Hãy thêm buổi học mới nếu cần.")

// beforeCancelShiftLock: điểm móc cho test, chạy ngay trước khi lấy khoá của lớp (mọi kiểm tra ngoài khoá đã xong). Test đặt một rào
// chờ để nhiều lần huỷ chắc chắn chen nhau ở đây, chứng minh việc đọc lại trong khoá chứ không phải nhờ may mắn về thời điểm.
var beforeCancelShiftLock = func(sessionID uuid.UUID) {}

// sessionCancelEdit áp các sửa khác của request PUT lên dòng vừa đọc lại trong khoá và trả các cột đã đổi.
type sessionCancelEdit func(fresh *model.ClassSession) []string

// cancelWithLessonShift huỷ buổi sessionID trong MỘT transaction dưới khoá tạo buổi của lớp:
//   - đọc lại buổi với SELECT ... FOR UPDATE; đã huỷ (huỷ đồng thời, bấm hai lần) thì không làm gì nữa;
//   - chỉ ghi các cột đã đổi (status, cancelled_at, cancel_reason, các sửa của PUT; bài bị gỡ khỏi buổi huỷ);
//   - buổi có bài: bài của nó và của các buổi có bài phía sau lùi sang buổi kế tiếp, bài cuối sang buổi bù.
//
// Trả kết quả và buổi sau khi huỷ (để trả về cho PUT).
func (s *ScheduleService) cancelWithLessonShift(ctx context.Context, sessionID, classID, actorID uuid.UUID, reason string, now time.Time,
	edit sessionCancelEdit) (*dto.SessionCancelResultDTO, *model.ClassSession, error) {
	result := &dto.SessionCancelResultDTO{CancelledSessionID: sessionID}
	var fresh, makeup *model.ClassSession
	var classEnd *time.Time
	var touched []uuid.UUID // buổi bị đổi: buổi huỷ và các buổi nhận bài mới
	already := false
	beforeCancelShiftLock(sessionID)
	err := s.repo.RunInClassSessionLock(ctx, classID, func(txCtx context.Context) error {
		var err error
		if fresh, err = s.repo.LockSessionForUpdate(txCtx, sessionID); err != nil {
			return err
		}
		if fresh == nil {
			return ErrClassSessionNotFound
		}
		if fresh.Status == model.SessionCancelled {
			already = true
			return nil
		}
		if err := requireSessionNotStarted(fresh, now); err != nil {
			return err
		}
		origDate, origStart := fresh.Date, fresh.StartTime
		cols := []string{"status", "cancelled_at"}
		fresh.Status, fresh.CancelledAt = model.SessionCancelled, &now
		if reason != "" {
			fresh.CancelReason = &reason
			cols = append(cols, "cancel_reason")
		}
		if edit != nil {
			cols = append(cols, edit(fresh)...)
		}
		lesson, section := fresh.LessonID, fresh.SectionID
		if lesson != nil { // bài đã dời đi: buổi huỷ không còn dạy bài nào
			fresh.LessonID, fresh.SectionID = nil, nil
			cols = append(cols, "lesson_id", "section_id")
		}
		if err := s.repo.UpdateSession(txCtx, fresh, cols...); err != nil {
			return err
		}
		touched = append(touched, fresh.ID)
		if lesson == nil {
			return nil
		}
		later, err := s.repo.LessonSessionsAfter(txCtx, classID, origDate, origStart, fresh.ID)
		if err != nil {
			return err
		}
		for i := range later {
			next, nextSection := later[i].LessonID, later[i].SectionID
			if err := s.repo.SetSessionLesson(txCtx, later[i].ID, lesson, section); err != nil {
				return err
			}
			touched = append(touched, later[i].ID)
			lesson, section = next, nextSection
		}
		result.ShiftedSessions = len(later)
		m, err := s.makeupSession(txCtx, fresh, origDate, origStart, now)
		if err != nil {
			return err
		}
		m.LessonID, m.SectionID, m.MakeupForSessionID = lesson, section, &fresh.ID
		note := fmt.Sprintf("Buổi bù cho buổi %d ngày %s", fresh.SessionNumber, origDate.Format("02/01/2006"))
		m.Notes = &note
		if err := s.repo.CreateNumberedSessionInTx(txCtx, m); err != nil {
			return err
		}
		if err := s.repo.ExtendClassPlanTo(txCtx, classID, m.Date); err != nil {
			return err
		}
		makeup, classEnd = m, &m.Date
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if already {
		return result, fresh, nil
	}
	s.invalidateScheduleCache(ctx, classID)
	s.invalidateSessionCache(ctx, classID)
	if makeup != nil {
		// Đã commit: lỗi đọc lại buổi bù (số điểm danh, bài) không được biến thành lỗi huỷ buổi, nếu không người gọi hiểu là buổi chưa
		// huỷ (vd đơn xin nghỉ bị đưa về chờ duyệt) và học viên không được báo. Chỉ thiếu chi tiết buổi bù trong phản hồi.
		if out, err := s.sessionResponse(ctx, makeup); err != nil {
			log.Printf("[schedule] huỷ buổi %s đã lưu nhưng không đọc lại được buổi bù %s: %v", sessionID, makeup.ID, err)
		} else {
			result.MakeupSession = out
		}
		end := classEnd.Format(dateLayout)
		result.ClassEndDate = &end
	}
	// Phòng live theo buổi: đóng phòng của buổi huỷ, cập nhật các buổi nhận bài mới và buổi bù (SyncSession đọc lại hàng theo id).
	for _, id := range touched {
		s.syncLiveRoom(ctx, &model.ClassSession{BaseModel: model.BaseModel{ID: id}})
	}
	if makeup != nil {
		s.syncLiveRoom(ctx, makeup)
	}
	s.notifySessionCancelled(ctx, fresh, makeup, actorID, touched)
	return result, fresh, nil
}

// makeupSession: buổi bù ở khung trống đầu tiên sau buổi chưa huỷ muộn nhất của lớp (hoặc sau buổi vừa huỷ nếu không còn buổi nào),
// và không bao giờ trước lúc này (giờ Việt Nam).
func (s *ScheduleService) makeupSession(txCtx context.Context, cancelled *model.ClassSession, origDate time.Time, origStart model.TimeOfDay,
	now time.Time) (*model.ClassSession, error) {
	baseDate, baseStart, baseEnd := origDate, origStart, cancelled.EndTime
	last, err := s.repo.LastActiveSession(txCtx, cancelled.ClassID)
	if err != nil {
		return nil, err
	}
	if last != nil {
		baseDate, baseStart, baseEnd = last.Date, last.StartTime, last.EndTime
	}
	today := ictToday(now)
	nowClock := model.TimeOfDay(now.In(sessionDayZone).Format("15:04"))
	upcoming := func(d time.Time, start model.TimeOfDay) bool {
		return d.After(today) || (d.Equal(today) && start > nowClock)
	}
	from := baseDate
	if today.After(from) {
		from = today
	}
	limit := from.AddDate(0, 0, makeupSearchDays)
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
	// GD1 B1d: buổi bù dùng phòng mặc định của lớp; khung mà phòng đó đã bị lớp khác chiếm không tính là trống.
	roomCls, err := s.roomClass(txCtx, cancelled.ClassID, false)
	if err != nil {
		return nil, err
	}
	free := func(d time.Time, start, end model.TimeOfDay) (bool, error) {
		busy, err := s.repo.HasOverlappingSession(txCtx, cancelled.ClassID, d, start, end, nil)
		if err != nil || busy {
			return !busy, err
		}
		if s.rooms == nil || roomCls == nil || roomCls.OrganizationID == nil || roomCls.RoomID == nil {
			return true, nil
		}
		other, err := s.rooms.FirstRoomConflict(txCtx, *roomCls.OrganizationID, roomCls.ID, *roomCls.RoomID, d, start, end, nil)
		return other == uuid.Nil, err
	}
	if len(schedules) == 0 { // lớp không có lịch tuần: cùng thứ, cùng giờ với buổi cuối, các tuần sau
		for d := baseDate.AddDate(0, 0, 7); !d.After(limit); d = d.AddDate(0, 0, 7) {
			if !upcoming(d, baseStart) {
				continue
			}
			ok, err := free(d, baseStart, baseEnd)
			if err != nil {
				return nil, err
			}
			if ok {
				return &model.ClassSession{ClassID: cancelled.ClassID, Date: d, StartTime: baseStart, EndTime: baseEnd, Status: model.SessionScheduled}, nil
			}
		}
		return nil, ErrMakeupSlotNotFound
	}
	for d := from; !d.After(limit); d = d.AddDate(0, 0, 1) {
		for i := range schedules {
			sch := &schedules[i]
			if sch.DayOfWeek != int(d.Weekday()) || d.Before(sch.EffectiveFrom) || !upcoming(d, sch.StartTime) ||
				(d.Equal(baseDate) && sch.StartTime < baseEnd) {
				continue
			}
			skipped, err := s.repo.CancelledSlotOnDate(txCtx, cancelled.ClassID, sch.ID, d, sch.StartTime, sch.EndTime)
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

// notifySessionCancelled: thông báo in-app cho giảng viên lớp, giảng viên dạy thay của các buổi bị đổi, học viên đang học và phụ huynh đã
// liên kết của họ, trừ người vừa huỷ. Lỗi chỉ log: buổi đã huỷ xong.
func (s *ScheduleService) notifySessionCancelled(ctx context.Context, session *model.ClassSession, makeup *model.ClassSession, actorID uuid.UUID,
	touched []uuid.UUID) {
	if s.sessionNotice == nil {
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
	s.notifyClassScheduleAudience(ctx, session.ClassID, session.ID, actorID, touched, "Buổi học đã huỷ", content)
}

// notifyClassScheduleAudience gửi một thông báo đổi lịch của lớp cho giảng viên lớp, giảng viên dạy thay của các buổi touched, học viên
// đang học và phụ huynh đã liên kết của họ, trừ actorID. logID chỉ để ghi log. Lỗi chỉ log: thay đổi lịch đã lưu xong.
func (s *ScheduleService) notifyClassScheduleAudience(ctx context.Context, classID, logID, actorID uuid.UUID, touched []uuid.UUID, title, content string) {
	if s.sessionNotice == nil {
		return
	}
	teachers, students, err := s.repo.ClassAudience(ctx, classID)
	if err != nil {
		log.Printf("[schedule] không lấy được người nhận thông báo %q của %s: %v", title, logID, err)
		return
	}
	// Giảng viên dạy thay của các buổi bị đổi cũng là người dạy buổi đó.
	if subs, err := s.repo.SessionSubstitutes(ctx, touched); err != nil {
		log.Printf("[schedule] không lấy được giảng viên dạy thay của %s: %v", logID, err)
	} else {
		teachers = append(teachers, subs...)
	}
	send := func(users []uuid.UUID, refType string, refID uuid.UUID) {
		seen := map[uuid.UUID]bool{actorID: true}
		ids := make([]uuid.UUID, 0, len(users))
		for _, u := range users {
			if !seen[u] {
				seen[u] = true
				ids = append(ids, u)
			}
		}
		if len(ids) == 0 {
			return
		}
		ref, id := refType, refID
		if err := s.sessionNotice.SendNotification(dto.CreateNotificationDTO{Title: title, Content: content,
			NotificationType: "lesson_reminder", ReferenceType: &ref, ReferenceID: &id, UserIDs: ids}); err != nil {
			log.Printf("[schedule] gửi thông báo %q của %s (%s) lỗi: %v", title, logID, refType, err)
		}
	}
	send(teachers, "teacher_schedule", classID)
	send(students, "student_schedule", classID)
	// Phụ huynh đã liên kết: một thông báo theo từng con, mở lịch của con đó.
	links, err := s.repo.ActiveParentsOf(ctx, students)
	if err != nil {
		log.Printf("[schedule] không lấy được phụ huynh của lớp %s: %v", classID, err)
		return
	}
	byChild := map[uuid.UUID][]uuid.UUID{}
	order := []uuid.UUID{}
	for _, l := range links {
		if _, ok := byChild[l.ChildID]; !ok {
			order = append(order, l.ChildID)
		}
		byChild[l.ChildID] = append(byChild[l.ChildID], l.ParentID)
	}
	for _, child := range order {
		send(byChild[child], "child_schedule", child)
	}
}
