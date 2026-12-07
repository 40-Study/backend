package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type ScheduleServiceInterface interface {
	// ClassSchedule
	CreateSchedule(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateClassScheduleDTO) (*dto.ClassScheduleResponseDTO, error)
	GetSchedulesByClass(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool) ([]dto.ClassScheduleResponseDTO, error)
	GetScheduleByID(ctx context.Context, id, actorID uuid.UUID, isAdmin bool) (*dto.ClassScheduleResponseDTO, error)
	UpdateSchedule(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, req dto.UpdateClassScheduleDTO) (*dto.ClassScheduleResponseDTO, error)
	DeleteSchedule(ctx context.Context, id, actorID uuid.UUID, isAdmin bool) error

	// ClassSession
	CreateSession(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateClassSessionDTO) (*dto.ClassSessionResponseDTO, error)
	GetSessionsByClass(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, page, pageSize int, opts repository.SessionListOptions) (*dto.ClassSessionListDTO, error)
	GetSessionByID(ctx context.Context, id, actorID uuid.UUID, isAdmin bool) (*dto.ClassSessionResponseDTO, error)
	UpdateSession(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, req dto.UpdateClassSessionDTO) (*dto.ClassSessionResponseDTO, error)
	CancelSession(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, reason string) error
	// CreateSessionFromSchedule tạo (hoặc trả lại) buổi thật của đúng một ngày của lịch lặp; created=false khi đã có.
	CreateSessionFromSchedule(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateSessionFromScheduleDTO) (*dto.ClassSessionResponseDTO, bool, error)
	// GenerateSessions trả thêm các ngày bị bỏ qua (QA4-T06) để giảng viên biết buổi nào không được sinh và vì sao.
	GenerateSessions(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.GenerateSessionsDTO) ([]dto.ClassSessionResponseDTO, []dto.SkippedSessionDTO, error)
	// ProposeSchedule / ConfirmSchedulePlan: lịch theo khung chương trình (schedule_proposal.go, schedule_plan_confirm.go).
	ProposeSchedule(ctx context.Context, actorID uuid.UUID, isAdmin bool, req dto.ScheduleProposalRequestDTO) (*dto.ScheduleProposalDTO, error)
	ConfirmSchedulePlan(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.ConfirmSchedulePlanDTO) (*dto.ConfirmSchedulePlanResultDTO, error)

	// SessionAttendance
	GetSessionAttendances(ctx context.Context, sessionID, requesterID uuid.UUID, isAdmin bool) ([]dto.SessionAttendanceResponseDTO, error)
	MarkAttendance(ctx context.Context, sessionID uuid.UUID, req dto.MarkAttendanceDTO, verifiedBy uuid.UUID, isAdmin bool) (*dto.SessionAttendanceResponseDTO, error)
	BulkMarkAttendance(ctx context.Context, sessionID uuid.UUID, req dto.BulkMarkAttendanceDTO, verifiedBy uuid.UUID, isAdmin bool) ([]dto.SessionAttendanceResponseDTO, error)
	UpdateAttendance(ctx context.Context, sessionID, id uuid.UUID, req dto.UpdateSessionAttendanceDTO, verifiedBy uuid.UUID, isAdmin bool) (*dto.SessionAttendanceResponseDTO, error)
	StudentCheckIn(ctx context.Context, sessionID, studentID uuid.UUID) (*dto.SessionAttendanceResponseDTO, error)
	StudentCheckOut(ctx context.Context, sessionID, studentID uuid.UUID) (*dto.SessionAttendanceResponseDTO, error)
	GetMyAttendances(ctx context.Context, studentID uuid.UUID, page, pageSize int) ([]dto.SessionAttendanceResponseDTO, int64, error)

	// Timetable
	GetClassTimetable(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool) (*dto.TimetableResponseDTO, error)
	GetMyTimetable(ctx context.Context, userID uuid.UUID, role string, filter dto.TimetableOrgFilter) (*dto.TimetableResponseDTO, error)
	GetMyTimetableWithSessions(ctx context.Context, userID uuid.UUID, role string, from, to time.Time, filter dto.TimetableOrgFilter) (*dto.TimetableResponseDTO, error)

	// Reminder
	GetReminderSettings(ctx context.Context, userID uuid.UUID) ([]dto.ReminderSettingResponseDTO, error)
	UpdateReminderSetting(ctx context.Context, userID uuid.UUID, req dto.UpdateReminderSettingDTO) (*dto.ReminderSettingResponseDTO, error)
}

type ScheduleService struct {
	repo       repository.ScheduleRepositoryInterface
	classRepo  repository.ClassRepositoryInterface
	courseRepo repository.CourseRepositoryInterface
	redis      *redis.Client
	queue      *asynq_queue.Queue
	authz      ClassAuthorizer
	// parentNotice (lane BE-TRACK): báo phụ huynh khi con vắng/muộn — schedule_parent_notice.go.
	parentNotice attendanceNoticeSender
	// sessionNotice: thông báo in-app khi huỷ buổi / thêm buổi bù (schedule_session_cancel_shift.go).
	sessionNotice sessionChangeNotifier
	// liveRoomSync: xem SetLiveRoomSync (schedule_live_room_hook.go).
	liveRoomSync func(ctx context.Context, session *model.ClassSession, now time.Time, reactivated bool) error
	// rooms: phòng học của tổ chức (GD1 B1d, org_room_assign.go). Nil = không gắn phòng riêng cho buổi, không kiểm trùng phòng.
	rooms OrgRoomLookup
}

func NewScheduleService(
	repo repository.ScheduleRepositoryInterface,
	classRepo repository.ClassRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface,
	redis *redis.Client,
	queue *asynq_queue.Queue,
) *ScheduleService {
	return &ScheduleService{repo: repo, classRepo: classRepo, courseRepo: courseRepo, redis: redis, queue: queue}
}

// WithAuthorizer gắn PermissionChecker để chủ/quản trị tổ chức quản lý lịch, buổi học của lớp tổ chức mình (B-05).
func (s *ScheduleService) WithAuthorizer(authz ClassAuthorizer) *ScheduleService {
	s.authz = authz
	return s
}

// ============================================================================
// AUTHZ (S5): lịch học và buổi học của lớp. Trước đây không kiểm gì: học viên bất kỳ tạo, sửa, xoá,
// huỷ buổi và đọc lịch của lớp bất kỳ. Dùng lại helper của lớp (class_access.go), không định nghĩa quyền mới:
//   - ghi (lịch, buổi, điểm danh buổi): người quản lý lớp (giảng viên lớp, chủ khoá, người tạo) và admin;
//     người xem được lớp nhưng không quản lý -> 403; người không xem được -> 404.
//   - đọc lịch, buổi, thời khoá biểu: thành viên lớp, người quản lý lớp và admin; người khác -> 404.
// ============================================================================

// ErrScheduleNotFound / ErrClassSessionNotFound: bản ghi không tồn tại (404). Không dùng ErrSessionNotFound
// vì đó là buổi livestream, tài nguyên khác.
var (
	ErrScheduleNotFound     = errors.New("schedule not found")
	ErrClassSessionNotFound = errors.New("class session not found")
)

// Giới hạn tự điểm danh (lane P, câu hỏi mở 5 của rà soát phân quyền): trước đây học viên check-in buổi
// bất kỳ lúc nào, kể cả buổi năm ngoái hay buổi đã huỷ, nên "có mặt" không nói lên điều gì.
var (
	// ErrCheckInOutsideSessionDay: hôm nay (giờ Việt Nam) không phải ngày của buổi học.
	ErrCheckInOutsideSessionDay = errors.New("check-in is only open on the day of the session")
	// ErrSessionClosedForCheckIn: buổi đã huỷ hoặc đã kết thúc.
	ErrSessionClosedForCheckIn = errors.New("session is cancelled or already completed")
	// ErrGenerateRangeTooLong: khoảng ngày sinh buổi vượt maxGenerateSessionDays.
	ErrGenerateRangeTooLong = errors.New("date range for generating sessions is too long")
	// ErrSessionTimeOrder (B-10): giờ kết thúc không sau giờ bắt đầu. 400.
	ErrSessionTimeOrder = errors.New("giờ kết thúc phải sau giờ bắt đầu")
	// ErrSessionOverlap (B-10): buổi trùng giờ với buổi khác của cùng lớp hoặc của một giảng viên
	// của lớp. 409 (đúng người, xung đột lịch).
	ErrSessionOverlap = errors.New("buổi học trùng giờ với một buổi khác của lớp này hoặc của giảng viên lớp")
	// ErrSessionNotStarted (QA4-T07): giảng viên điểm danh trước giờ bắt đầu của buổi (giờ Việt Nam). 422.
	ErrSessionNotStarted = errors.New("Buổi học chưa tới giờ bắt đầu nên chưa thể điểm danh.")
	// ErrSessionAlreadyStarted (QA5 R4): huỷ một buổi đã tới giờ bắt đầu (giờ Việt Nam). 422.
	ErrSessionAlreadyStarted = errors.New("Buổi học đã bắt đầu hoặc đã diễn ra nên không thể huỷ.")
)

// requireSessionNotStarted (QA5 R4): chỉ huỷ được buổi còn TRƯỚC giờ bắt đầu (date + start_time, giờ Việt Nam).
// Khác requireSessionStarted (so theo ngày): huỷ cần chính xác tới giờ, buổi 08:00 hôm nay không huỷ được lúc 09:00.
func requireSessionNotStarted(session *model.ClassSession, now time.Time) error {
	start, err := session.StartTime.On(session.Date, sessionDayZone)
	if err != nil {
		return err
	}
	if !now.Before(start) {
		return ErrSessionAlreadyStarted
	}
	return nil
}

// attendanceSessionTitle: tên buổi cho dòng điểm danh — chủ đề nếu có, không thì "Buổi N".
func attendanceSessionTitle(session *model.ClassSession) string {
	if session.Topic != nil && strings.TrimSpace(*session.Topic) != "" {
		return *session.Topic
	}
	return fmt.Sprintf("Buổi %d", session.SessionNumber)
}

// requireSessionStarted: chỉ ghi điểm danh từ GIỜ BẮT ĐẦU của buổi (date + start_time, giờ Việt Nam) trở đi; sau khi buổi
// kết thúc vẫn ghi được (bổ sung). Giờ bắt đầu hỏng thì lùi về so theo ngày lịch như trước.
func requireSessionStarted(session *model.ClassSession, now time.Time) error {
	if start, err := session.StartTime.On(session.Date, sessionDayZone); err == nil {
		if now.Before(start) {
			return ErrSessionNotStarted
		}
		return nil
	}
	sy, sm, sd := session.Date.Date()
	ny, nm, nd := now.In(sessionDayZone).Date()
	if time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC).After(time.Date(ny, nm, nd, 0, 0, 0, 0, time.UTC)) {
		return ErrSessionNotStarted
	}
	return nil
}

// ensureSessionSlotFree kiểm giờ của một buổi: kết thúc phải sau bắt đầu và không trùng buổi nào
// khác (cùng lớp, hoặc lớp khác có chung giảng viên). Buổi đã huỷ không tính là chiếm giờ.
// excludeID != nil khi sửa: không tự trùng với chính nó.
func (s *ScheduleService) ensureSessionSlotFree(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) error {
	// TimeOfDay luôn dạng "HH:MM" đủ 2 chữ số nên so chuỗi cũng là so thời gian (xem model.TimeOfDay).
	if end <= start {
		return ErrSessionTimeOrder
	}
	overlap, err := s.repo.HasOverlappingSession(ctx, classID, date, start, end, excludeID)
	if err != nil {
		return err
	}
	if overlap {
		return ErrSessionOverlap
	}
	return nil
}

// ensureOneOffSlotFree: như ensureSessionSlotFree, thêm buổi lặp tuần chưa sinh (buổi "ma" thời khoá biểu vẫn vẽ). Dùng
// cho buổi lẻ/buổi bù và dời buổi; sinh buổi từ chính lịch lặp thì không xét (buổi ma đó là chính nó).
func (s *ScheduleService) ensureOneOffSlotFree(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) error {
	if err := s.ensureSessionSlotFree(ctx, classID, date, start, end, excludeID); err != nil {
		return err
	}
	overlap, err := s.repo.HasOverlappingWeeklyOccurrence(ctx, classID, date, start, end)
	if err != nil {
		return err
	}
	if overlap {
		return ErrSessionOverlap
	}
	return nil
}

const (
	// sessionDayUTCOffsetHours: múi giờ của "ngày buổi học". Cột class_sessions.date là kiểu date
	// (không múi giờ), còn giờ bắt đầu/kết thúc thì chưa thống nhất kiểu cột (rà soát S5, câu hỏi 9)
	// nên khung check-in chỉ dựa vào NGÀY. Việt Nam không có giờ mùa hè nên dùng độ lệch cố định.
	sessionDayUTCOffsetHours = 7
	// maxGenerateSessionDays: trần khoảng ngày của POST /classes/:classId/sessions/generate (một năm
	// có nhuận); trước đây một yêu cầu có thể sinh hàng chục nghìn buổi.
	maxGenerateSessionDays = 366
)

var sessionDayZone = time.FixedZone("ICT", sessionDayUTCOffsetHours*60*60)

// requireCheckInOpen: chỉ cho tự điểm danh khi buổi chưa huỷ/kết thúc và hôm nay đúng là ngày của buổi.
// Ngày của buổi lấy nguyên các trường lịch của cột date (đã là ngày, không có múi giờ).
func requireCheckInOpen(session *model.ClassSession, now time.Time) error {
	if session.Status == model.SessionCancelled || session.Status == model.SessionCompleted {
		return ErrSessionClosedForCheckIn
	}
	sy, sm, sd := session.Date.Date()
	ny, nm, nd := now.In(sessionDayZone).Date()
	if sy != ny || sm != nm || sd != nd {
		return ErrCheckInOutsideSessionDay
	}
	return nil
}

// requireClassWrite: người quản lý lớp và admin qua; người xem được lớp mà không quản lý nhận
// ErrNotClassTeacher (403); người không xem được nhận ErrClassNotFound (404); lớp đã lưu trữ ErrClassArchived (409).
func (s *ScheduleService) requireClassWrite(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID uuid.UUID) error {
	return ensureClassWriteOpenOrg(ctx, s.classRepo, s.courseRepo, s.authz, actorID, classID, isAdmin, orgScheduleWritePerms)
}

// requireClassRead: thành viên lớp, người quản lý lớp, admin; người khác 404.
func (s *ScheduleService) requireClassRead(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID uuid.UUID) error {
	elevated, err := classReadAccessAsAdmin(ctx, s.classRepo, s.authz, actorID, classID, isAdmin, orgScheduleReadPerms)
	if err != nil {
		return err
	}
	return ensureClassVisible(ctx, s.classRepo, s.courseRepo, actorID, classID, elevated)
}

// scheduleClass / sessionClass: lớp của bản ghi (quyền xét trên lớp THẬT của bản ghi, không tin :classId
// trên URL, nên đặt id lịch/buổi của lớp khác vào URL lớp mình không đi qua được).
func (s *ScheduleService) scheduleClass(ctx context.Context, id uuid.UUID) (*model.ClassSchedule, error) {
	schedule, err := s.repo.GetScheduleByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if schedule == nil {
		return nil, ErrScheduleNotFound
	}
	return schedule, nil
}

func (s *ScheduleService) sessionClass(ctx context.Context, id uuid.UUID) (*model.ClassSession, error) {
	session, err := s.repo.GetSessionByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if session == nil {
		return nil, ErrClassSessionNotFound
	}
	return session, nil
}

// ============================================================================
// CACHE HELPERS
// ============================================================================

const (
	schedulesCachePrefix = "schedules:class:"
	sessionsCachePrefix  = "sessions:class:"
	timetableCachePrefix = "timetable:user:"
	scheduleCacheTTL     = 15 * time.Minute
)

func (s *ScheduleService) invalidateScheduleCache(ctx context.Context, classID uuid.UUID) {
	if s.redis != nil {
		s.redis.Del(ctx, schedulesCachePrefix+classID.String())
		// Lịch lặp của lớp nằm trong cache thời khoá biểu của từng giảng viên/học viên của lớp: xoá để họ thấy thay đổi ngay.
		s.invalidateClassTimetables(ctx, classID)
	}
}

// invalidateClassTimetables xoá cache thời khoá biểu (GET /me/timetable) của mọi người gắn với lớp. Lỗi đọc chỉ ghi log, cache
// tự hết hạn sau scheduleCacheTTL.
func (s *ScheduleService) invalidateClassTimetables(ctx context.Context, classID uuid.UUID) {
	userIDs, orgID, err := s.repo.GetClassTimetableAudience(ctx, classID)
	if err != nil {
		log.Printf("[TimetableCache] đọc người dùng của lớp %s để xoá cache lịch: %v", classID, err)
		return
	}
	invalidateUserTimetables(ctx, s.redis, orgID, userIDs...)
}

func (s *ScheduleService) invalidateSessionCache(ctx context.Context, classID uuid.UUID) {
	if s.redis != nil {
		s.redis.Del(ctx, sessionsCachePrefix+classID.String())
	}
}

// ============================================================================
// CLASS SCHEDULE
// ============================================================================

func (s *ScheduleService) CreateSchedule(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateClassScheduleDTO) (*dto.ClassScheduleResponseDTO, error) {
	if err := s.requireClassWrite(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	effectiveFrom, err := time.Parse("2006-01-02", req.EffectiveFrom)
	if err != nil {
		return nil, errors.New("invalid effective_from date format, use YYYY-MM-DD")
	}
	startTime, err := parseClockField("start_time", req.StartTime)
	if err != nil {
		return nil, err
	}
	endTime, err := parseClockField("end_time", req.EndTime)
	if err != nil {
		return nil, err
	}
	// Lịch lặp tuần cũng phải có giờ kết thúc sau giờ bắt đầu: GenerateSessions sinh buổi từ đây, một lịch
	// end<=start sẽ sinh hàng loạt buổi vô nghĩa (review R3 MINOR 1).
	if endTime <= startTime {
		return nil, ErrSessionTimeOrder
	}

	if req.DayOfWeek == nil || *req.DayOfWeek < 0 || *req.DayOfWeek > 6 {
		return nil, apperr.BadRequestCode("INVALID_DAY_OF_WEEK", "Thứ trong tuần phải từ 0 (Chủ nhật) đến 6 (Thứ bảy).")
	}

	schedule := &model.ClassSchedule{
		ClassID:       classID,
		DayOfWeek:     *req.DayOfWeek,
		StartTime:     startTime,
		EndTime:       endTime,
		IsActive:      true,
		EffectiveFrom: effectiveFrom,
	}

	if req.Room != "" {
		schedule.Room = &req.Room
	}
	if req.EffectiveUntil != "" {
		t, err := time.Parse("2006-01-02", req.EffectiveUntil)
		if err != nil {
			return nil, errors.New("invalid effective_until date format, use YYYY-MM-DD")
		}
		schedule.EffectiveUntil = &t
	}

	// Dưới khoá tạo buổi của lớp như "Xác nhận lịch": lịch tuần tạo tay và lịch của bản xác nhận không chen nhau (bản xác nhận kiểm
	// lớp chưa có lịch trong cùng khoá).
	// Trùng lịch tuần của lớp khác cùng giảng viên thì chặn (409), như buổi học trùng giờ; không còn là cảnh báo.
	if err := s.repo.RunInClassSessionLock(ctx, classID, func(txCtx context.Context) error {
		if err := s.ensureNoTeacherOverlap(txCtx, schedule); err != nil {
			return err
		}
		return s.repo.CreateScheduleInTx(txCtx, schedule)
	}); err != nil {
		return nil, err
	}

	s.invalidateScheduleCache(ctx, classID)
	return s.mapScheduleToDTO(schedule), nil
}

func (s *ScheduleService) GetSchedulesByClass(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool) ([]dto.ClassScheduleResponseDTO, error) {
	if err := s.requireClassRead(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	// Check cache
	if s.redis != nil {
		cacheKey := schedulesCachePrefix + classID.String()
		cached, err := s.redis.Get(ctx, cacheKey).Result()
		if err == nil {
			var result []dto.ClassScheduleResponseDTO
			if json.Unmarshal([]byte(cached), &result) == nil {
				return result, nil
			}
		}
	}

	schedules, err := s.repo.GetSchedulesByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}

	result := make([]dto.ClassScheduleResponseDTO, len(schedules))
	for i, sch := range schedules {
		result[i] = *s.mapScheduleToDTO(&sch)
	}

	// Cache result
	if s.redis != nil {
		if data, err := json.Marshal(result); err == nil {
			s.redis.Set(ctx, schedulesCachePrefix+classID.String(), data, scheduleCacheTTL)
		}
	}

	return result, nil
}

func (s *ScheduleService) GetScheduleByID(ctx context.Context, id, actorID uuid.UUID, isAdmin bool) (*dto.ClassScheduleResponseDTO, error) {
	schedule, err := s.scheduleClass(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.requireClassRead(ctx, actorID, isAdmin, schedule.ClassID); err != nil {
		return nil, err
	}
	return s.mapScheduleToDTO(schedule), nil
}

func (s *ScheduleService) UpdateSchedule(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, req dto.UpdateClassScheduleDTO) (*dto.ClassScheduleResponseDTO, error) {
	schedule, err := s.scheduleClass(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.requireClassWrite(ctx, actorID, isAdmin, schedule.ClassID); err != nil {
		return nil, err
	}

	// Mọi thứ nằm trong một transaction dưới khoá tạo buổi của lớp, và dòng lịch được khoá + đọc lại ở đây: "luật cũ" lấy từ dòng
	// mới nhất, nên hai lần sửa đồng thời không lan truyền dựa trên một bản cũ.
	var (
		saved *model.ClassSchedule
		cur   scheduleRule
		res   *schedulePropagation
	)
	err = s.repo.RunInClassSessionLock(ctx, schedule.ClassID, func(txCtx context.Context) error {
		fresh, err := s.repo.LockScheduleForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if fresh == nil {
			return ErrScheduleNotFound
		}
		old := ruleOf(fresh)
		if err := applyScheduleUpdate(fresh, req); err != nil {
			return err
		}
		saved, cur = fresh, ruleOf(fresh)
		// Chỉ đổi phòng thì buổi đã sinh không đổi (buổi đọc phòng từ lịch). Đổi thứ/giờ/hiệu lực/bật-tắt thì phải kiểm trùng lịch
		// giảng viên và lan sang các buổi sắp tới (schedule_edit_propagation.go).
		timingChanged := !cur.sameOccurrences(old)
		if timingChanged && cur.active {
			if err := s.ensureNoTeacherOverlap(txCtx, fresh); err != nil {
				return err
			}
		}
		if err := s.repo.UpdateSchedule(txCtx, fresh); err != nil {
			return err
		}
		if !timingChanged || !cur.active { // tắt lịch: các buổi đã sinh giữ nguyên, chỉ ngừng sinh thêm
			return nil
		}
		res, err = s.propagateScheduleEdit(txCtx, fresh, old, false, time.Now())
		return err
	})
	if err != nil {
		return nil, err
	}
	s.afterSchedulePropagation(ctx, saved, &cur, actorID, res)
	return s.mapScheduleToDTO(saved), nil
}

// applyScheduleUpdate áp các trường có trong request lên lịch; kiểm giờ trên giá trị SAU khi áp.
func applyScheduleUpdate(schedule *model.ClassSchedule, req dto.UpdateClassScheduleDTO) error {
	var err error
	if req.DayOfWeek != nil {
		schedule.DayOfWeek = *req.DayOfWeek
	}
	if req.StartTime != nil {
		if schedule.StartTime, err = parseClockField("start_time", *req.StartTime); err != nil {
			return err
		}
	}
	if req.EndTime != nil {
		if schedule.EndTime, err = parseClockField("end_time", *req.EndTime); err != nil {
			return err
		}
	}
	// Chỉ sửa một đầu giờ cũng không được làm lịch end<=start.
	if schedule.EndTime <= schedule.StartTime {
		return ErrSessionTimeOrder
	}
	if req.Room != nil {
		schedule.Room = req.Room
	}
	if req.IsActive != nil {
		schedule.IsActive = *req.IsActive
	}
	if req.EffectiveFrom != nil {
		t, err := time.Parse("2006-01-02", *req.EffectiveFrom)
		if err != nil {
			return errors.New("invalid effective_from date format")
		}
		schedule.EffectiveFrom = t
	}
	if req.EffectiveUntil != nil {
		t, err := time.Parse("2006-01-02", *req.EffectiveUntil)
		if err != nil {
			return errors.New("invalid effective_until date format")
		}
		schedule.EffectiveUntil = &t
	}
	return nil
}

func (s *ScheduleService) DeleteSchedule(ctx context.Context, id, actorID uuid.UUID, isAdmin bool) error {
	schedule, err := s.scheduleClass(ctx, id)
	if err != nil {
		return err
	}
	if err := s.requireClassWrite(ctx, actorID, isAdmin, schedule.ClassID); err != nil {
		return err
	}

	// Xoá lịch xoá luôn các buổi sắp tới còn nguyên theo lịch (chưa điểm danh, chưa sửa riêng); buổi đã qua/đã sửa giữ lại.
	var res *schedulePropagation
	err = s.repo.RunInClassSessionLock(ctx, schedule.ClassID, func(txCtx context.Context) error {
		fresh, err := s.repo.LockScheduleForUpdate(txCtx, id)
		if err != nil {
			return err
		}
		if fresh == nil { // đã bị xoá đồng thời
			return ErrScheduleNotFound
		}
		if res, err = s.propagateScheduleEdit(txCtx, fresh, ruleOf(fresh), true, time.Now()); err != nil {
			return err
		}
		return s.repo.DeleteSchedule(txCtx, id)
	})
	if err != nil {
		return err
	}
	s.afterSchedulePropagation(ctx, schedule, nil, actorID, res)
	return nil
}

// ============================================================================
// CLASS SESSION
// ============================================================================

func (s *ScheduleService) CreateSession(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.CreateClassSessionDTO) (*dto.ClassSessionResponseDTO, error) {
	if err := s.requireClassWrite(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	date, err := time.Parse("2006-01-02", req.Date)
	if err != nil {
		return nil, errors.New("invalid date format, use YYYY-MM-DD")
	}
	startTime, err := parseClockField("start_time", req.StartTime)
	if err != nil {
		return nil, err
	}
	endTime, err := parseClockField("end_time", req.EndTime)
	if err != nil {
		return nil, err
	}

	session := &model.ClassSession{
		ClassID:       classID,
		Date:          date,
		StartTime:     startTime,
		EndTime:       endTime,
		Status:        model.SessionScheduled,
	}

	if req.Topic != "" {
		session.Topic = &req.Topic
	}
	if req.Notes != "" {
		session.Notes = &req.Notes
	}
	// GD1 B1d: phòng riêng (kiểm sơ bộ ở đây, kiểm lại có khoá trong transaction tạo buổi).
	class, err := s.roomClass(ctx, classID, req.RoomID != nil)
	if err != nil {
		return nil, err
	}
	if req.RoomID != nil {
		if err := validateRoomForOrg(ctx, s.rooms, class.OrganizationID, *req.RoomID); err != nil {
			return nil, err
		}
		session.RoomID = req.RoomID
	}

	// Kiểm giờ trống + gán số buổi + tạo nằm chung một khoá của lớp với sinh hàng loạt và tạo từ lịch lặp. Trùng phòng kiểm SAU
	// trùng giờ lớp/giảng viên (trùng với chính lớp vẫn là ErrSessionOverlap).
	err = s.repo.CreateSessionSerialized(ctx, session, func(txCtx context.Context) error {
		if err := s.ensureOneOffSlotFree(txCtx, classID, date, startTime, endTime, nil); err != nil {
			return err
		}
		return guardSessionRoom(txCtx, s.rooms, class, session, nil, true)
	})
	if err != nil {
		return nil, err
	}

	s.invalidateSessionCache(ctx, classID)
	return s.sessionResponse(ctx, session)
}

func (s *ScheduleService) GetSessionsByClass(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, page, pageSize int, opts repository.SessionListOptions) (*dto.ClassSessionListDTO, error) {
	if err := s.requireClassRead(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 50)

	sessions, total, page, err := s.repo.GetSessionsByClassID(ctx, classID, page, pageSize, opts)
	if err != nil {
		return nil, err
	}

	data := make([]dto.ClassSessionResponseDTO, len(sessions))
	items := make([]*dto.ClassSessionResponseDTO, len(sessions))
	for i := range sessions {
		data[i] = *s.mapSessionToDTO(&sessions[i])
		items[i] = &data[i]
	}
	if err := s.attachAttendanceProgress(ctx, items...); err != nil {
		return nil, err
	}
	if err := s.attachSessionLessons(ctx, items...); err != nil {
		return nil, err
	}
	classAccess, err := s.classTeachingAccess(ctx, classID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	archived, err := s.classArchived(ctx, classID)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for i := range sessions {
		data[i].Viewer = substituteAccess(classAccess, &sessions[i], actorID, now).archivedAdjusted(archived).viewer()
	}

	return &dto.ClassSessionListDTO{
		Data:     data,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *ScheduleService) GetSessionByID(ctx context.Context, id, actorID uuid.UUID, isAdmin bool) (*dto.ClassSessionResponseDTO, error) {
	session, err := s.sessionClass(ctx, id)
	if err != nil {
		return nil, err
	}
	// Người dạy thay đúng buổi này xem được buổi dù không thuộc lớp; người khác phải đọc được lớp.
	substitute := isActiveSubstitute(session, actorID, time.Now())
	if !substitute {
		if err := s.requireClassRead(ctx, actorID, isAdmin, session.ClassID); err != nil {
			return nil, err
		}
	}
	out, err := s.sessionResponse(ctx, session)
	if err != nil {
		return nil, err
	}
	access, err := s.sessionAccess(ctx, session, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	archived, err := s.classArchived(ctx, session.ClassID)
	if err != nil {
		return nil, err
	}
	out.Viewer = access.archivedAdjusted(archived).viewer()
	return out, nil
}

func (s *ScheduleService) UpdateSession(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, req dto.UpdateClassSessionDTO) (*dto.ClassSessionResponseDTO, error) {
	session, err := s.sessionClass(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.requireClassWrite(ctx, actorID, isAdmin, session.ClassID); err != nil {
		return nil, err
	}

	// QA6 (round 3, M1): huỷ qua PUT cũng phải qua luật R4 như CancelSession (không huỷ buổi đã tới giờ bắt đầu) và ghi
	// CancelledAt. Kiểm theo ngày/giờ ĐÃ LƯU, trước khi áp bất kỳ chỉnh sửa nào, để không né luật bằng cách vừa dời
	// buổi sang tương lai vừa huỷ.
	cancelling := req.Status != nil && model.ClassSessionStatus(*req.Status) == model.SessionCancelled && session.Status != model.SessionCancelled
	cancelNow := time.Now()
	if cancelling {
		if err := requireSessionNotStarted(session, cancelNow); err != nil {
			return nil, err
		}
	}

	var columns []string
	if req.Date != nil {
		columns = append(columns, "date")
		date, err := time.Parse("2006-01-02", *req.Date)
		if err != nil {
			return nil, errors.New("invalid date format")
		}
		session.Date = date
	}
	if req.StartTime != nil {
		columns = append(columns, "start_time")
		if session.StartTime, err = parseClockField("start_time", *req.StartTime); err != nil {
			return nil, err
		}
	}
	if req.EndTime != nil {
		columns = append(columns, "end_time")
		if session.EndTime, err = parseClockField("end_time", *req.EndTime); err != nil {
			return nil, err
		}
	}
	wasCancelled := session.Status == model.SessionCancelled
	if req.Status != nil {
		session.Status = model.ClassSessionStatus(*req.Status)
		columns = append(columns, "status")
	}
	if cancelling {
		session.CancelledAt = &cancelNow
		columns = append(columns, "cancelled_at")
	}
	// B-10: chỉ kiểm giờ khi sửa ngày/giờ của buổi còn hiệu lực — đổi ghi chú hay huỷ buổi không bị
	// chặn vì một buổi cũ đã lỡ trùng giờ từ trước. Buổi huỷ không chiếm giờ, nên khi mở lại (huỷ -> còn hiệu
	// lực) cũng phải kiểm dù không đổi ngày/giờ: trong lúc huỷ có thể đã có buổi khác vào chỗ đó.
	reactivated := wasCancelled && session.Status != model.SessionCancelled
	if (req.Date != nil || req.StartTime != nil || req.EndTime != nil || reactivated) && session.Status != model.SessionCancelled {
		if err := s.ensureOneOffSlotFree(ctx, session.ClassID, session.Date, session.StartTime, session.EndTime, &session.ID); err != nil {
			return nil, err
		}
	}
	if req.Topic != nil {
		session.Topic = req.Topic
		columns = append(columns, "topic")
	}
	if req.Notes != nil {
		session.Notes = req.Notes
		columns = append(columns, "notes")
	}
	// GD1 B1d: phòng riêng của buổi; trùng phòng (phòng hiệu lực) kiểm lúc ghi khi đổi ngày/giờ/phòng hoặc mở lại buổi.
	// Chỉ đọc lớp khi sửa có thể đụng phòng (đặt/gỡ phòng — gỡ thì về phòng của lớp —, đổi ngày/giờ, mở lại buổi).
	var roomClass *model.Class
	if (req.RoomID != nil && !req.ClearRoom) || (s.rooms != nil && (req.ClearRoom || req.Date != nil || req.StartTime != nil || req.EndTime != nil || reactivated)) {
		if roomClass, err = s.roomClass(ctx, session.ClassID, req.RoomID != nil && !req.ClearRoom); err != nil {
			return nil, err
		}
	}
	roomChanged := false
	if roomClass != nil {
		if roomChanged, err = s.applySessionRoomOnUpdate(ctx, roomClass, session, req.RoomID, req.ClearRoom); err != nil {
			return nil, err
		}
	} else if req.ClearRoom && session.RoomID != nil {
		session.RoomID, roomChanged = nil, true
	}
	if roomChanged {
		columns = append(columns, "room_id")
	}
	guardRoom := roomClass != nil && session.Status != model.SessionCancelled &&
		(req.Date != nil || req.StartTime != nil || req.EndTime != nil || reactivated || roomChanged)

	if cancelling {
		// Huỷ qua PUT cũng dồn bài và thêm buổi bù như DELETE; các sửa khác của request áp lên dòng đọc lại trong khoá, chỉ ghi cột đã đổi.
		edit := func(fresh *model.ClassSession) []string {
			var cols []string
			if req.Date != nil {
				fresh.Date, cols = session.Date, append(cols, "date")
			}
			if req.StartTime != nil {
				fresh.StartTime, cols = session.StartTime, append(cols, "start_time")
			}
			if req.EndTime != nil {
				fresh.EndTime, cols = session.EndTime, append(cols, "end_time")
			}
			if req.Topic != nil {
				fresh.Topic, cols = req.Topic, append(cols, "topic")
			}
			if req.Notes != nil {
				fresh.Notes, cols = req.Notes, append(cols, "notes")
			}
			if roomChanged {
				fresh.RoomID, cols = session.RoomID, append(cols, "room_id")
			}
			return cols
		}
		_, fresh, err := s.cancelWithLessonShift(ctx, session.ID, session.ClassID, actorID, "", cancelNow, edit)
		if err != nil {
			return nil, err
		}
		return s.sessionResponse(ctx, fresh)
	}
	if reactivated {
		// Mở lại buổi đã huỷ mà bài đã dồn đi (có buổi bù): chặn, để không có hai buổi cùng dạy một bài.
		shifted, err := s.repo.HasMakeupFor(ctx, session.ID)
		if err != nil {
			return nil, err
		}
		if shifted {
			return nil, ErrReopenShiftedSession
		}
	}
	if guardRoom {
		// Khoá tạo buổi của lớp rồi khoá (phòng, ngày), kiểm phòng và ghi trong cùng transaction.
		err := s.repo.RunInClassSessionLock(ctx, session.ClassID, func(txCtx context.Context) error {
			if err := guardSessionRoom(txCtx, s.rooms, roomClass, session, &session.ID, roomChanged); err != nil {
				return err
			}
			if len(columns) == 0 {
				return nil
			}
			return s.repo.UpdateSession(txCtx, session, columns...)
		})
		if err != nil {
			return nil, err
		}
	} else if len(columns) > 0 {
		if err := s.repo.UpdateSession(ctx, session, columns...); err != nil {
			return nil, err
		}
	}
	if req.Date != nil || req.StartTime != nil || req.EndTime != nil || req.Status != nil {
		// Chỉ ngày/giờ/trạng thái ảnh hưởng phòng live; sửa ghi chú, chủ đề thì không.
		s.syncLiveRoomChange(ctx, session, reactivated)
	}

	s.invalidateSessionCache(ctx, session.ClassID)
	return s.sessionResponse(ctx, session)
}

func (s *ScheduleService) CancelSession(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, reason string) error {
	_, err := s.CancelSessionWithResult(ctx, id, actorID, isAdmin, reason)
	return err
}

// CancelSessionWithResult huỷ buổi như CancelSession và trả kết quả dồn bài / buổi bù (schedule_session_cancel_shift.go).
func (s *ScheduleService) CancelSessionWithResult(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, reason string) (*dto.SessionCancelResultDTO, error) {
	session, err := s.sessionClass(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.requireClassWrite(ctx, actorID, isAdmin, session.ClassID); err != nil {
		return nil, err
	}

	// Huỷ lại buổi đã huỷ (kể cả buổi đã qua): không làm gì, không báo lỗi. Kiểm lại trong khoá (huỷ đồng thời / bấm hai lần).
	if session.Status == model.SessionCancelled {
		return &dto.SessionCancelResultDTO{CancelledSessionID: session.ID}, nil
	}
	now := time.Now()
	if err := requireSessionNotStarted(session, now); err != nil {
		return nil, err
	}
	result, _, err := s.cancelWithLessonShift(ctx, session.ID, session.ClassID, actorID, reason, now, nil)
	return result, err
}

func (s *ScheduleService) GenerateSessions(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool, req dto.GenerateSessionsDTO) ([]dto.ClassSessionResponseDTO, []dto.SkippedSessionDTO, error) {
	if err := s.requireClassWrite(ctx, actorID, isAdmin, classID); err != nil {
		return nil, nil, err
	}
	// MEDIUM-3 (review 261129): lỗi input là KnownError 400 để handler nào chuyển sang RespondServiceError cũng không
	// biến chúng thành 500 (scheduleFail hiện fallback 400 nên body không đổi).
	startDate, err := time.Parse("2006-01-02", req.StartDate)
	if err != nil {
		return nil, nil, apperr.BadRequest("invalid start_date format")
	}
	endDate, err := time.Parse("2006-01-02", req.EndDate)
	if err != nil {
		return nil, nil, apperr.BadRequest("invalid end_date format")
	}
	if endDate.Sub(startDate) > maxGenerateSessionDays*24*time.Hour {
		return nil, nil, ErrGenerateRangeTooLong
	}

	schedules, err := s.repo.GetSchedulesByClassID(ctx, classID)
	if err != nil {
		return nil, nil, err
	}

	if len(schedules) == 0 {
		return nil, nil, apperr.BadRequest("no recurring schedules found for this class")
	}

	// W3-BE: buổi đã HUỶ của một lịch lặp không được sinh lại (huỷ có chủ ý, vd nghỉ lễ). Buổi huỷ không chiếm giờ
	// (HasOverlappingSession bỏ qua), nên không có bước kiểm này thì chạy lại 'sinh buổi' làm buổi huỷ quay về.
	cancelled, err := s.repo.GetCancelledScheduledSessions(ctx, []uuid.UUID{classID}, req.StartDate, req.EndDate)
	if err != nil {
		return nil, nil, err
	}
	wasCancelled := make(map[string]struct{}, len(cancelled))
	for _, c := range cancelled {
		if c.ScheduleID != nil {
			wasCancelled[c.ScheduleID.String()+"|"+c.Date.Format("2006-01-02")] = struct{}{}
		}
	}
	// QA4-T06: mọi ngày không sinh được đều báo về (kể cả khi tất cả bị bỏ qua, trả kèm lỗi 409).
	skipped := make([]dto.SkippedSessionDTO, 0)

	var sessions []model.ClassSession
	for d := startDate; !d.After(endDate); d = d.AddDate(0, 0, 1) {
		weekday := int(d.Weekday())
		for _, sch := range schedules {
			if !sch.IsActive || sch.DayOfWeek != weekday {
				continue
			}
			if d.Before(sch.EffectiveFrom) {
				continue
			}
			if sch.EffectiveUntil != nil && d.After(*sch.EffectiveUntil) {
				continue
			}
			if _, gone := wasCancelled[sch.ID.String()+"|"+d.Format("2006-01-02")]; gone {
				skipped = append(skipped, dto.SkippedSessionDTO{Date: d.Format("2006-01-02"), Reason: dto.SkippedSessionCancelled})
				continue
			}

			sessions = append(sessions, model.ClassSession{
				ClassID:    classID,
				ScheduleID: &sch.ID,
				Date:       d,
				StartTime:  sch.StartTime,
				EndTime:    sch.EndTime,
				Status:     model.SessionScheduled,
			})
		}
	}

	if len(sessions) == 0 {
		if len(skipped) > 0 {
			// Mọi ngày còn lại đều là buổi đã huỷ: không có gì mới để sinh (cùng nghĩa với sinh lại khoảng đã sinh).
			return nil, sortSkippedSessions(skipped), ErrSessionOverlap
		}
		return nil, nil, apperr.BadRequest("no sessions generated for the given date range")
	}

	// Sinh hàng loạt cũng qua cùng luật giờ với CreateSession (review R3 MINOR 4). Buổi trùng giờ với một buổi
	// đã có (của lớp hoặc của giảng viên lớp) bị BỎ QUA thay vì làm hỏng cả lô: chạy lại "sinh buổi" cho một
	// khoảng ngày đã sinh trước đó phải idempotent (không nhân đôi buổi, cũng không 409 vì chính các buổi
	// mình đã sinh). Kiểm tuần tự ngay trước khi tạo từng buổi nên hai lịch lặp trùng giờ nhau trong cùng
	// lô cũng chỉ sinh được một. Số buổi gán lúc tạo để buổi bị bỏ qua không để lại lỗ hổng số thứ tự.
	// QA4-T06: buổi lớp đã có sẵn đúng khung giờ (chạy lại "sinh buổi") là "duplicate"; mọi trùng giờ khác (lớp/giảng
	// viên khác, hoặc hai lịch lặp giao nhau) là "overlap". Danh sách trả về cho web thay vì chỉ log.
	existing, err := s.repo.GetSessionsByDateRange(ctx, classID, req.StartDate, req.EndDate)
	if err != nil {
		return nil, nil, err
	}
	ownSlots := make(map[string]struct{}, len(existing))
	for _, e := range existing {
		if e.Status != model.SessionCancelled {
			ownSlots[sessionSlotKey(e)] = struct{}{}
		}
	}
	// GD1 B1d: buổi sinh ra dùng phòng mặc định của lớp; ngày phòng đã bị lớp khác chiếm thì bỏ qua (reason room_busy). Một
	// truy vấn cho cả khoảng, không khoá theo phòng (lịch tổng gắn cờ nếu có lớp chen vào cùng lúc).
	roomCls, err := s.roomClass(ctx, classID, false)
	if err != nil {
		return nil, nil, err
	}
	busyRoom, err := roomBusySlotsFor(ctx, s.rooms, roomCls, startDate, endDate)
	if err != nil {
		return nil, nil, err
	}
	created := make([]model.ClassSession, 0, len(sessions))
	for i := range sessions {
		// Từng buổi kiểm giờ và tạo dưới khoá của lớp (chung với tạo lẻ và tạo từ lịch lặp), số buổi gán lúc tạo nên buổi bị
		// bỏ qua không để lại lỗ hổng.
		sess := &sessions[i]
		if firstBusySlot(busyRoom, sess.Date, sess.StartTime, sess.EndTime) != uuid.Nil {
			skipped = append(skipped, dto.SkippedSessionDTO{Date: sess.Date.Format("2006-01-02"), Reason: dto.SkippedSessionRoomBusy})
			continue
		}
		err := s.repo.CreateSessionSerialized(ctx, sess, func(txCtx context.Context) error {
			return s.ensureSessionSlotFree(txCtx, classID, sess.Date, sess.StartTime, sess.EndTime, nil)
		})
		if errors.Is(err, ErrSessionOverlap) || errors.Is(err, ErrSessionTimeOrder) {
			reason := dto.SkippedSessionOverlap
			if _, dup := ownSlots[sessionSlotKey(*sess)]; dup {
				reason = dto.SkippedSessionDuplicate
			}
			skipped = append(skipped, dto.SkippedSessionDTO{Date: sess.Date.Format("2006-01-02"), Reason: reason})
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("failed to create session on %s: %w", sess.Date.Format("2006-01-02"), err)
		}
		created = append(created, sessions[i])
		ownSlots[sessionSlotKey(sessions[i])] = struct{}{}
	}
	if len(skipped) > 0 {
		log.Printf("GenerateSessions: lớp %s bỏ qua %d/%d buổi trùng giờ", classID, len(skipped), len(sessions))
	}
	// Mọi buổi đều trùng: báo 409 thay vì trả danh sách rỗng như thể thành công, kèm danh sách ngày bị bỏ qua.
	if len(created) == 0 {
		return nil, sortSkippedSessions(skipped), ErrSessionOverlap
	}

	s.invalidateSessionCache(ctx, classID)

	result := make([]dto.ClassSessionResponseDTO, len(created))
	items := make([]*dto.ClassSessionResponseDTO, len(created))
	for i := range created {
		result[i] = *s.mapSessionToDTO(&created[i])
		items[i] = &result[i]
	}
	if err := s.attachAttendanceProgress(ctx, items...); err != nil {
		return nil, nil, err
	}
	return result, sortSkippedSessions(skipped), nil
}

// sortSkippedSessions: theo ngày tăng dần (buổi đã huỷ được ghi nhận trước các buổi trùng giờ trong vòng lặp).
func sortSkippedSessions(skipped []dto.SkippedSessionDTO) []dto.SkippedSessionDTO {
	sort.SliceStable(skipped, func(i, j int) bool { return skipped[i].Date < skipped[j].Date })
	return skipped
}

// sessionSlotKey: ngày + khung giờ của một buổi, để nhận ra buổi lớp đã có đúng khung đó.
func sessionSlotKey(cs model.ClassSession) string {
	return cs.Date.Format("2006-01-02") + "|" + string(cs.StartTime) + "|" + string(cs.EndTime)
}

// ============================================================================
// SESSION ATTENDANCE
// ============================================================================

// ErrStudentNotInSession: học viên trong danh sách điểm danh không đang học lớp của buổi (400).
var ErrStudentNotInSession = errors.New("student is not an active member of this session's class")

// requireStudentInSession (S5, cùng lỗi M-4 của điểm danh lớp): chỉ ghi điểm danh cho học viên đang học lớp của buổi.
func (s *ScheduleService) requireStudentInSession(ctx context.Context, sessionID, studentID uuid.UUID) error {
	allowed, err := s.repo.StudentCanAttendSession(ctx, sessionID, studentID)
	if err != nil {
		return fmt.Errorf("check student session membership: %w", err)
	}
	if !allowed {
		return ErrStudentNotInSession
	}
	return nil
}

func (s *ScheduleService) requireStudentSessionAccess(ctx context.Context, sessionID, studentID uuid.UUID) error {
	allowed, err := s.repo.StudentCanAttendSession(ctx, sessionID, studentID)
	if err != nil {
		return fmt.Errorf("check student session access: %w", err)
	}
	if !allowed {
		return ErrClassSessionNotFound
	}
	return nil
}

func (s *ScheduleService) GetSessionAttendances(ctx context.Context, sessionID, requesterID uuid.UUID, isAdmin bool) ([]dto.SessionAttendanceResponseDTO, error) {
	if _, err := s.requireAttendanceAccess(ctx, sessionID, requesterID, isAdmin, false); err != nil {
		return nil, err
	}
	atts, err := s.repo.GetAttendancesBySessionID(ctx, sessionID)
	if err != nil {
		return nil, err
	}

	result := make([]dto.SessionAttendanceResponseDTO, len(atts))
	for i, att := range atts {
		result[i] = *s.mapAttendanceToDTO(&att)
	}
	return result, nil
}

func (s *ScheduleService) MarkAttendance(ctx context.Context, sessionID uuid.UUID, req dto.MarkAttendanceDTO, verifiedBy uuid.UUID, isAdmin bool) (*dto.SessionAttendanceResponseDTO, error) {
	session, err := s.requireAttendanceAccess(ctx, sessionID, verifiedBy, isAdmin, true)
	if err != nil {
		return nil, err
	}
	if err := requireSessionStarted(session, time.Now()); err != nil {
		return nil, err
	}
	studentID, err := uuid.Parse(req.StudentID)
	if err != nil {
		return nil, errors.New("invalid student_id")
	}
	if err := s.requireStudentInSession(ctx, sessionID, studentID); err != nil {
		return nil, err
	}

	existing, err := s.repo.GetAttendanceBySessionAndStudent(ctx, sessionID, studentID)
	if err != nil {
		return nil, fmt.Errorf("check existing attendance: %w", err)
	}
	if existing != nil {
		return nil, NewAttendanceAlreadyRecordedError(studentID)
	}

	att := &model.SessionAttendance{
		SessionID:  sessionID,
		StudentID:  studentID,
		Status:     model.AttendanceStatus(req.Status),
		VerifiedBy: &verifiedBy,
	}
	if req.Note != "" {
		att.Note = &req.Note
	}

	if err := s.repo.CreateAttendance(ctx, att); err != nil {
		return nil, s.mapAttendanceUniqueViolation(ctx, sessionID, []uuid.UUID{studentID}, err)
	}
	s.notifyParentsOfAttendance(ctx, att, "")

	created, _ := s.repo.GetAttendanceByID(ctx, att.ID)
	if created != nil {
		return s.mapAttendanceToDTO(created), nil
	}
	return s.mapAttendanceToDTO(att), nil
}

func (s *ScheduleService) BulkMarkAttendance(ctx context.Context, sessionID uuid.UUID, req dto.BulkMarkAttendanceDTO, verifiedBy uuid.UUID, isAdmin bool) ([]dto.SessionAttendanceResponseDTO, error) {
	session, err := s.requireAttendanceAccess(ctx, sessionID, verifiedBy, isAdmin, true)
	if err != nil {
		return nil, err
	}
	if err := requireSessionStarted(session, time.Now()); err != nil {
		return nil, err
	}
	attendances := make([]model.SessionAttendance, 0, len(req.Attendances))
	seen := make(map[uuid.UUID]struct{}, len(req.Attendances))
	for _, item := range req.Attendances {
		studentID, err := uuid.Parse(item.StudentID)
		if err != nil {
			return nil, fmt.Errorf("invalid student_id %q", item.StudentID)
		}
		if _, duplicate := seen[studentID]; duplicate {
			return nil, fmt.Errorf("student %s appears more than once", studentID)
		}
		seen[studentID] = struct{}{}
		if err := s.requireStudentInSession(ctx, sessionID, studentID); err != nil {
			return nil, err
		}

		existing, err := s.repo.GetAttendanceBySessionAndStudent(ctx, sessionID, studentID)
		if err != nil {
			return nil, fmt.Errorf("check attendance for student %s: %w", studentID, err)
		}
		if existing != nil {
			return nil, NewAttendanceAlreadyRecordedError(studentID)
		}

		attendance := model.SessionAttendance{
			SessionID:  sessionID,
			StudentID:  studentID,
			Status:     model.AttendanceStatus(item.Status),
			VerifiedBy: &verifiedBy,
		}
		if item.Note != "" {
			attendance.Note = &item.Note
		}
		attendances = append(attendances, attendance)
	}

	if err := s.repo.BulkCreateAttendance(ctx, attendances); err != nil {
		studentIDs := make([]uuid.UUID, len(attendances))
		for i := range attendances {
			studentIDs[i] = attendances[i].StudentID
		}
		return nil, s.mapAttendanceUniqueViolation(ctx, sessionID, studentIDs, err)
	}

	results := make([]dto.SessionAttendanceResponseDTO, len(attendances))
	for i := range attendances {
		results[i] = *s.mapAttendanceToDTO(&attendances[i])
	}
	s.notifyParentsOfAttendanceAsync(attendances)
	return results, nil
}

func (s *ScheduleService) UpdateAttendance(ctx context.Context, sessionID, id uuid.UUID, req dto.UpdateSessionAttendanceDTO, verifiedBy uuid.UUID, isAdmin bool) (*dto.SessionAttendanceResponseDTO, error) {
	session, err := s.requireAttendanceAccess(ctx, sessionID, verifiedBy, isAdmin, true)
	if err != nil {
		return nil, err
	}
	if err := requireSessionStarted(session, time.Now()); err != nil {
		return nil, err
	}
	att, err := s.repo.GetAttendanceByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if att == nil {
		return nil, errors.New("attendance not found")
	}
	if att.SessionID != sessionID {
		return nil, errors.New("attendance does not belong to this session")
	}

	prevStatus := att.Status
	if req.Status != nil {
		att.Status = model.AttendanceStatus(*req.Status)
	}
	if req.Note != nil {
		att.Note = req.Note
	}
	if req.LateMinutes != nil {
		att.LateMinutes = *req.LateMinutes
	}

	if err := s.repo.UpdateAttendance(ctx, att); err != nil {
		return nil, err
	}
	s.notifyParentsOfAttendance(ctx, att, prevStatus)
	return s.mapAttendanceToDTO(att), nil
}

func (s *ScheduleService) StudentCheckIn(ctx context.Context, sessionID, studentID uuid.UUID) (*dto.SessionAttendanceResponseDTO, error) {
	if err := s.requireStudentSessionAccess(ctx, sessionID, studentID); err != nil {
		return nil, err
	}
	now := time.Now()
	// Sau bước quyền (người ngoài lớp vẫn 404): học viên trong lớp mới biết buổi đó có/đóng hay không.
	session, err := s.sessionClass(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// W3-BE: lớp đã lưu trữ chỉ đọc, kể cả điểm danh tự động của học viên (quyền xét trước ở requireStudentSessionAccess).
	// Phí sàn: lớp của đối tác hết hạn thì học viên không tự điểm danh vào / ra.
	if classPartnerLocked(ctx, session.ClassID) {
		return nil, ErrPartnerLocked
	}
	if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
		return nil, err
	}
	if err := requireCheckInOpen(session, now); err != nil {
		return nil, err
	}
	existing, err := s.repo.GetAttendanceBySessionAndStudent(ctx, sessionID, studentID)
	if err != nil {
		return nil, fmt.Errorf("get attendance for check-in: %w", err)
	}
	if existing != nil {
		existing.CheckInTime = &now
		existing.Status = model.AttendancePresent
		if err := s.repo.UpdateAttendance(ctx, existing); err != nil {
			return nil, err
		}
		return s.mapAttendanceToDTO(existing), nil
	}

	att := &model.SessionAttendance{
		SessionID:   sessionID,
		StudentID:   studentID,
		Status:      model.AttendancePresent,
		CheckInTime: &now,
	}
	if err := s.repo.CreateAttendance(ctx, att); err != nil {
		return nil, err
	}
	return s.mapAttendanceToDTO(att), nil
}

func (s *ScheduleService) StudentCheckOut(ctx context.Context, sessionID, studentID uuid.UUID) (*dto.SessionAttendanceResponseDTO, error) {
	if err := s.requireStudentSessionAccess(ctx, sessionID, studentID); err != nil {
		return nil, err
	}
	session, err := s.sessionClass(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	// Phí sàn: lớp của đối tác hết hạn thì học viên không tự điểm danh vào / ra.
	if classPartnerLocked(ctx, session.ClassID) {
		return nil, ErrPartnerLocked
	}
	if err := ensureClassWritable(ctx, s.classRepo, session.ClassID); err != nil {
		return nil, err
	}
	att, err := s.repo.GetAttendanceBySessionAndStudent(ctx, sessionID, studentID)
	if err != nil {
		return nil, fmt.Errorf("get attendance for check-out: %w", err)
	}
	if att == nil || att.CheckInTime == nil {
		return nil, errors.New("no check-in found for this session")
	}

	now := time.Now()
	att.CheckOutTime = &now
	if err := s.repo.UpdateAttendance(ctx, att); err != nil {
		return nil, err
	}
	return s.mapAttendanceToDTO(att), nil
}

func (s *ScheduleService) GetMyAttendances(ctx context.Context, studentID uuid.UUID, page, pageSize int) ([]dto.SessionAttendanceResponseDTO, int64, error) {
	page = utils.ClampPage(page)
	pageSize = utils.ClampPageSize(pageSize, 20, 50)

	atts, total, err := s.repo.GetStudentAttendanceHistory(ctx, studentID, page, pageSize)
	if err != nil {
		return nil, 0, err
	}

	result := make([]dto.SessionAttendanceResponseDTO, len(atts))
	for i, att := range atts {
		result[i] = *s.mapAttendanceToDTO(&att)
		// QA5 R2: GetStudentAttendanceHistory preload Session + Session.Class, đủ để nói dòng này của lớp nào, buổi nào.
		result[i].ClassName = att.Session.Class.Name
		classID := att.Session.ClassID
		result[i].ClassID = &classID
		result[i].SessionTitle = attendanceSessionTitle(&att.Session)
		// QA7-S7-01 (C15): ngày + giờ bắt đầu theo lịch của buổi. Dữ liệu giờ hỏng thì để vắng, không bịa một mốc giờ.
		if start, err := att.Session.StartTime.On(att.Session.Date, sessionDayZone); err == nil {
			result[i].SessionStartTime = &start
		}
	}
	return result, total, nil
}

// ============================================================================
// TIMETABLE
// ============================================================================

func (s *ScheduleService) GetClassTimetable(ctx context.Context, classID, actorID uuid.UUID, isAdmin bool) (*dto.TimetableResponseDTO, error) {
	if err := s.requireClassRead(ctx, actorID, isAdmin, classID); err != nil {
		return nil, err
	}
	schedules, err := s.repo.GetSchedulesByClassID(ctx, classID)
	if err != nil {
		return nil, err
	}

	entries := make([]dto.TimetableEntryDTO, 0, len(schedules))
	for _, sch := range schedules {
		if !sch.IsActive {
			continue
		}
		entry := dto.TimetableEntryDTO{
			ScheduleID: &sch.ID,
			ClassID:    sch.ClassID,
			DayOfWeek:  sch.DayOfWeek,
			StartTime:  sch.StartTime.String(),
			EndTime:    sch.EndTime.String(),
			Room:       sch.Room,
			Status:     "active",
		}
		if sch.Class.Name != "" {
			entry.ClassName = sch.Class.Name
		}
		from := sch.EffectiveFrom.Format("2006-01-02")
		entry.EffectiveFrom = &from
		if sch.EffectiveUntil != nil {
			until := sch.EffectiveUntil.Format("2006-01-02")
			entry.EffectiveUntil = &until
		}
		entries = append(entries, entry)
	}
	entries, err = annotateTimetableClassInfo(ctx, s.repo, entries)
	if err != nil {
		return nil, err
	}

	return &dto.TimetableResponseDTO{Entries: entries}, nil
}

// GetMyTimetable: lịch lặp tuần của mọi lớp mình dạy/học, lọc theo nguồn lớp (filter), mỗi mục kèm tổ chức
// sở hữu lớp.
func (s *ScheduleService) GetMyTimetable(ctx context.Context, userID uuid.UUID, role string, filter dto.TimetableOrgFilter) (*dto.TimetableResponseDTO, error) {
	result, err := s.myWeeklyTimetable(ctx, userID, role, filter)
	if err != nil {
		return nil, err
	}
	if result.Entries, err = s.finishTimetableEntries(ctx, userID, role == "TEACHER", result.Entries); err != nil {
		return nil, err
	}
	return result, nil
}

// myClassIDs: lớp mình dạy (TEACHER) hoặc học, đã lọc theo nguồn lớp bằng SQL.
func (s *ScheduleService) myClassIDs(ctx context.Context, userID uuid.UUID, role string, filter dto.TimetableOrgFilter) ([]uuid.UUID, error) {
	var classIDs []uuid.UUID
	var err error
	if role == "TEACHER" {
		classIDs, err = s.repo.GetTeacherScheduleClassIDs(ctx, userID)
	} else {
		classIDs, err = s.repo.GetStudentClassIDs(ctx, userID)
	}
	if err != nil {
		return nil, err
	}
	return s.repo.FilterClassIDsByOrganization(ctx, classIDs, filter)
}

func (s *ScheduleService) myWeeklyTimetable(ctx context.Context, userID uuid.UUID, role string, filter dto.TimetableOrgFilter) (*dto.TimetableResponseDTO, error) {
	// Check cache — mỗi bộ lọc nguồn lớp một khoá riêng.
	cacheKey := timetableCachePrefix + userID.String() + filter.CacheSuffix()
	if s.redis != nil {
		cached, err := s.redis.Get(ctx, cacheKey).Result()
		if err == nil {
			var result dto.TimetableResponseDTO
			if json.Unmarshal([]byte(cached), &result) == nil {
				return &result, nil
			}
		}
	}

	classIDs, err := s.myClassIDs(ctx, userID, role, filter)
	if err != nil {
		return nil, err
	}

	if len(classIDs) == 0 {
		return &dto.TimetableResponseDTO{Entries: []dto.TimetableEntryDTO{}}, nil
	}

	schedules, err := s.repo.GetSchedulesByClassIDs(ctx, classIDs)
	if err != nil {
		return nil, err
	}

	entries := make([]dto.TimetableEntryDTO, 0, len(schedules))
	for _, sch := range schedules {
		entry := dto.TimetableEntryDTO{
			ScheduleID: &sch.ID,
			ClassID:    sch.ClassID,
			DayOfWeek:  sch.DayOfWeek,
			StartTime:  sch.StartTime.String(),
			EndTime:    sch.EndTime.String(),
			Room:       sch.Room,
			Status:     "active",
		}
		if sch.Class.Name != "" {
			entry.ClassName = sch.Class.Name
		}
		from := sch.EffectiveFrom.Format("2006-01-02")
		entry.EffectiveFrom = &from
		if sch.EffectiveUntil != nil {
			until := sch.EffectiveUntil.Format("2006-01-02")
			entry.EffectiveUntil = &until
		}
		entries = append(entries, entry)
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].DayOfWeek != entries[j].DayOfWeek {
			return entries[i].DayOfWeek < entries[j].DayOfWeek
		}
		return entries[i].StartTime < entries[j].StartTime
	})

	result := &dto.TimetableResponseDTO{Entries: entries}

	// Cache for 15 minutes
	if s.redis != nil {
		if data, err := json.Marshal(result); err == nil {
			s.redis.Set(ctx, cacheKey, data, scheduleCacheTTL)
		}
	}

	return result, nil
}

// maxTimetableSessionDays: trần khoảng ngày của GET /me/timetable?sessions_from&sessions_to.
const maxTimetableSessionDays = 120

// ErrTimetableRangeInvalid: khoảng ngày xin buổi học cụ thể sai thứ tự hoặc quá dài (400).
var ErrTimetableRangeInvalid = errors.New("invalid sessions range: sessions_to must not be before sessions_from and span at most 120 days")

// GetMyTimetableWithSessions (B-08): lịch lặp tuần như GetMyTimetable, cộng thêm các BUỔI HỌC CỤ THỂ chưa huỷ
// của lớp mình dạy/học trong [from, to] (mục có session_id + date). Trước đây lịch giảng viên chỉ vẽ
// livestream nên buổi tạo qua POST /classes/:id/sessions và lịch lặp của lớp không hiện ở đâu. Không cache
// phần buổi cụ thể (thay đổi theo từng thao tác tạo/sửa/huỷ buổi); lịch lặp vẫn đi qua cache cũ.
func (s *ScheduleService) GetMyTimetableWithSessions(ctx context.Context, userID uuid.UUID, role string, from, to time.Time, filter dto.TimetableOrgFilter) (*dto.TimetableResponseDTO, error) {
	if to.Before(from) || to.Sub(from) > maxTimetableSessionDays*24*time.Hour {
		return nil, ErrTimetableRangeInvalid
	}
	base, err := s.myWeeklyTimetable(ctx, userID, role, filter)
	if err != nil {
		return nil, err
	}

	classIDs, err := s.myClassIDs(ctx, userID, role, filter)
	if err != nil {
		return nil, err
	}
	fromDate, toDate := from.Format("2006-01-02"), to.Format("2006-01-02")
	var sessions []model.ClassSession
	if len(classIDs) > 0 {
		if sessions, err = s.repo.GetSessionsByClassIDsAndDateRange(ctx, classIDs, fromDate, toDate); err != nil {
			return nil, err
		}
	}
	isTeacher := role == "TEACHER"
	if isTeacher {
		if sessions, err = s.withSubstituteSessions(ctx, userID, sessions, fromDate, toDate, filter); err != nil {
			return nil, err
		}
	}
	if len(sessions) == 0 && len(classIDs) == 0 {
		if base.Entries, err = s.finishTimetableEntries(ctx, userID, isTeacher, base.Entries); err != nil {
			return nil, err
		}
		return base, nil
	}

	now := time.Now()
	entries := append([]dto.TimetableEntryDTO(nil), base.Entries...)
	for _, sess := range sessions {
		id := sess.ID
		date := sess.Date.Format("2006-01-02")
		liveID, liveStatus := sessionLiveRoom(&sess, now)
		entries = append(entries, dto.TimetableEntryDTO{
			LivestreamSessionID: liveID,
			LivestreamStatus:    liveStatus,
			SessionID:           &id,
			ScheduleID:          sess.ScheduleID,
			ClassName:           sess.Class.Name,
			ClassID:             sess.ClassID,
			DayOfWeek:           int(sess.Date.Weekday()),
			Date:                &date,
			StartTime:           sess.StartTime.String(),
			EndTime:             sess.EndTime.String(),
			Topic:               sess.Topic,
			Notes:               sess.Notes,
			Status:              string(effectiveSessionStatus(&sess, now)),
			SubstituteTeacherID: sess.SubstituteTeacherID,
		})
	}
	var occurrences []dto.TimetableOccurrenceDTO
	if len(classIDs) > 0 {
		cancelled, err := s.repo.GetCancelledScheduledSessions(ctx, classIDs, fromDate, toDate)
		if err != nil {
			return nil, err
		}
		for _, sess := range cancelled {
			occurrences = append(occurrences, dto.TimetableOccurrenceDTO{ScheduleID: *sess.ScheduleID, Date: sess.Date.Format("2006-01-02")})
		}
		ghosts, err := s.materializedGapOccurrences(ctx, classIDs, from, to)
		if err != nil {
			return nil, err
		}
		occurrences = append(occurrences, ghosts...)
	}
	if entries, err = s.finishTimetableEntries(ctx, userID, isTeacher, entries); err != nil {
		return nil, err
	}
	return &dto.TimetableResponseDTO{Entries: entries, Week: base.Week, CancelledOccurrences: occurrences}, nil
}

// ============================================================================
// REMINDER
// ============================================================================

// reminderEventTypes: mọi loại nhắc lịch, đúng thứ tự GET trả về (khớp CHECK event_type của reminder_settings và
// validate oneof của PUT).
var reminderEventTypes = []string{"class", "livestream", "assignment", "quiz"}

// Cấu hình mặc định cho loại chưa lưu phải mô tả đúng cái hệ thống THẬT SỰ gửi: bật (default của cột is_enabled,
// cũng là giá trị PUT dùng khi tạo dòng mà không gửi is_enabled), nhắc trước 15 phút qua thông báo trong app
// ("in_app": bản ghi hộp thông báo + sự kiện WebSocket). LessonReminderService.Sweep dùng CHÍNH các giá trị này cho
// người chưa lưu cấu hình (effectiveReminderPref), còn người đã lưu thì nhắc theo is_enabled + remind_before_minutes của
// họ (loại class/livestream). Hệ thống chưa có kênh push thiết bị (FCM/APNs) nên channels chưa có tác dụng, và
// assignment/quiz chưa có bộ gửi nhắc (xem API_DOCUMENTATION.md).
var (
	defaultReminderBeforeMinutes = []int32{15}
	defaultReminderChannels      = []string{"in_app"}
)

// GetReminderSettings luôn trả đủ 4 loại nhắc lịch: loại đã lưu lấy dòng trong DB (có id), loại chưa lưu lấy cấu
// hình mặc định (không có id). Trước đây user mới nhận [] và client phải tự đoán loại lẫn giá trị mặc định.
func (s *ScheduleService) GetReminderSettings(ctx context.Context, userID uuid.UUID) ([]dto.ReminderSettingResponseDTO, error) {
	settings, err := s.repo.GetReminderSettings(ctx, userID)
	if err != nil {
		return nil, err
	}

	saved := make(map[string]model.ReminderSetting, len(settings))
	for _, rs := range settings {
		saved[rs.EventType] = rs
	}

	result := make([]dto.ReminderSettingResponseDTO, 0, len(reminderEventTypes))
	for _, eventType := range reminderEventTypes {
		rs, ok := saved[eventType]
		if !ok {
			result = append(result, dto.ReminderSettingResponseDTO{
				EventType:           eventType,
				RemindBeforeMinutes: append([]int32(nil), defaultReminderBeforeMinutes...),
				Channels:            append([]string(nil), defaultReminderChannels...),
				IsEnabled:           true,
			})
			continue
		}
		id := rs.ID
		result = append(result, dto.ReminderSettingResponseDTO{
			ID:                  &id,
			EventType:           rs.EventType,
			RemindBeforeMinutes: rs.RemindBeforeMinutes,
			Channels:            rs.Channels,
			IsEnabled:           rs.IsEnabled,
		})
	}
	return result, nil
}

func (s *ScheduleService) UpdateReminderSetting(ctx context.Context, userID uuid.UUID, req dto.UpdateReminderSettingDTO) (*dto.ReminderSettingResponseDTO, error) {
	setting := &model.ReminderSetting{
		UserID:              userID,
		EventType:           req.EventType,
		RemindBeforeMinutes: pq.Int32Array(req.RemindBeforeMinutes),
		Channels:            pq.StringArray(req.Channels),
	}
	// Không gửi is_enabled: cấu hình mới bật, cấu hình đã có giữ nguyên trạng thái bật/tắt đang lưu.
	if err := s.repo.UpsertReminderSetting(ctx, setting, req.IsEnabled); err != nil {
		return nil, err
	}

	return &dto.ReminderSettingResponseDTO{
		ID:                  &setting.ID,
		EventType:           setting.EventType,
		RemindBeforeMinutes: setting.RemindBeforeMinutes,
		Channels:            setting.Channels,
		IsEnabled:           setting.IsEnabled,
	}, nil
}

// ============================================================================
// ASYNQ REMINDERS
// ============================================================================

// parseClockField đọc giờ trong ngày từ request ("HH:MM" hoặc "HH:MM:SS"). Lỗi là lỗi đầu vào:
// handler trả 400 qua scheduleFail.
func parseClockField(field, value string) (model.TimeOfDay, error) {
	t, err := model.ParseTimeOfDay(value)
	if err != nil {
		return "", fmt.Errorf("invalid %s: %w", field, err)
	}
	return t, nil
}

// ============================================================================
// MAPPERS
// ============================================================================

func (s *ScheduleService) mapScheduleToDTO(sch *model.ClassSchedule) *dto.ClassScheduleResponseDTO {
	return &dto.ClassScheduleResponseDTO{
		ID:             sch.ID,
		ClassID:        sch.ClassID,
		DayOfWeek:      sch.DayOfWeek,
		StartTime:      sch.StartTime.String(),
		EndTime:        sch.EndTime.String(),
		Room:           sch.Room,
		IsActive:       sch.IsActive,
		Materialized:   sch.Materialized,
		EffectiveFrom:  sch.EffectiveFrom,
		EffectiveUntil: sch.EffectiveUntil,
		CreatedAt:      sch.CreatedAt,
		Warnings:       []dto.ScheduleOverlapWarningDTO{},
	}
}

// mapSessionToDTO: status luôn là trạng thái suy ra từ giờ (effectiveSessionStatus), không phải cột đã lưu.
func (s *ScheduleService) mapSessionToDTO(sess *model.ClassSession) *dto.ClassSessionResponseDTO {
	return &dto.ClassSessionResponseDTO{
		ID:                  sess.ID,
		ClassID:             sess.ClassID,
		ScheduleID:          sess.ScheduleID,
		SessionNumber:       sess.SessionNumber,
		Date:                sess.Date.Format("2006-01-02"),
		StartTime:           sess.StartTime.String(),
		EndTime:             sess.EndTime.String(),
		Status:              string(effectiveSessionStatus(sess, time.Now())),
		SubstituteTeacherID: sess.SubstituteTeacherID,
		LessonID:            sess.LessonID,
		SectionID:           sess.SectionID,
		MakeupForSessionID:  sess.MakeupForSessionID,
		RoomID:              sess.RoomID,
		Topic:               sess.Topic,
		Notes:               sess.Notes,
		LivestreamSessionID: sess.LivestreamSessionID,
		CancelledAt:         sess.CancelledAt,
		CancelReason:        sess.CancelReason,
		CreatedAt:           sess.CreatedAt,
	}
}

func (s *ScheduleService) mapAttendanceToDTO(att *model.SessionAttendance) *dto.SessionAttendanceResponseDTO {
	studentName := ""
	if att.Student.UserName != "" {
		studentName = att.Student.UserName
	}
	if att.Student.FullName != nil {
		studentName = *att.Student.FullName
	}

	return &dto.SessionAttendanceResponseDTO{
		ID:                att.ID,
		SessionID:         att.SessionID,
		StudentID:         att.StudentID,
		StudentName:       studentName,
		Status:            string(att.Status),
		CheckInTime:       att.CheckInTime,
		CheckOutTime:      att.CheckOutTime,
		LateMinutes:       att.LateMinutes,
		EarlyLeaveMinutes: att.EarlyLeaveMinutes,
		Note:              att.Note,
		CreatedAt:         att.CreatedAt,
	}
}
