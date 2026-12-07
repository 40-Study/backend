package repository

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// ============================================================================
// SCHEDULE REPOSITORY
// ============================================================================

type ScheduleRepositoryInterface interface {
	// ClassSchedule
	CreateSchedule(ctx context.Context, schedule *model.ClassSchedule) error
	GetScheduleByID(ctx context.Context, id uuid.UUID) (*model.ClassSchedule, error)
	GetSchedulesByClassID(ctx context.Context, classID uuid.UUID) ([]model.ClassSchedule, error)
	UpdateSchedule(ctx context.Context, schedule *model.ClassSchedule) error
	DeleteSchedule(ctx context.Context, id uuid.UUID) error
	// LockScheduleForUpdate: đọc lại và khoá dòng lịch trong transaction của ctx (sửa/xoá lịch lan sang buổi); nil khi không có.
	LockScheduleForUpdate(ctx context.Context, id uuid.UUID) (*model.ClassSchedule, error)

	// ClassSession
	CreateSession(ctx context.Context, session *model.ClassSession) error
	// CreateSessionSerialized: kiểm giờ rồi tạo + gán số buổi dưới khoá tạo buổi của lớp (dùng chung với tạo từ lịch lặp).
	CreateSessionSerialized(ctx context.Context, session *model.ClassSession, beforeCreate func(ctx context.Context) error) error
	GetSessionByID(ctx context.Context, id uuid.UUID) (*model.ClassSession, error)
	GetSessionsByClassID(ctx context.Context, classID uuid.UUID, page, pageSize int, opts SessionListOptions) ([]model.ClassSession, int64, int, error)
	GetSessionsByDateRange(ctx context.Context, classID uuid.UUID, startDate, endDate string) ([]model.ClassSession, error)
	UpdateSession(ctx context.Context, session *model.ClassSession, columns ...string) error
	DeleteSession(ctx context.Context, id uuid.UUID) error
	GetUpcomingSessions(ctx context.Context, classID uuid.UUID, limit int) ([]model.ClassSession, error)
	// ListUpcomingSessionsForClasses: buổi chưa huỷ, chưa kết thúc của các lớp trong [from, to] (to zero = không giới hạn),
	// sắp theo ngày + giờ bắt đầu trên mọi lớp, phân trang; kèm tổng số buổi khớp.
	ListUpcomingSessionsForClasses(ctx context.Context, classIDs []uuid.UUID, q UpcomingSessionsQuery) ([]model.ClassSession, int64, error)
	// ClassPrimaryTeachers: giảng viên chính của từng lớp (không có thì giảng viên được phân công sớm nhất).
	ClassPrimaryTeachers(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]model.User, error)
	GetSessionsByClassIDsAndDateRange(ctx context.Context, classIDs []uuid.UUID, startDate, endDate string) ([]model.ClassSession, error)
	GetCancelledScheduledSessions(ctx context.Context, classIDs []uuid.UUID, startDate, endDate string) ([]model.ClassSession, error)
	HasOverlappingSession(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) (bool, error)
	// HasOverlappingWeeklyOccurrence: buổi lặp tuần CHƯA sinh thành class_sessions (buổi "ma" mà thời khoá biểu vẫn vẽ) giao giờ.
	HasOverlappingWeeklyOccurrence(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error)

	// Lan truyền sửa/xoá lịch tuần sang các buổi đã sinh (schedule_repository_propagation.go).
	SessionsOfScheduleForUpdate(ctx context.Context, scheduleID uuid.UUID) ([]model.ClassSession, error)
	SessionIDsWithAttendance(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	SessionIDsWithLeaveOrAbsenceRequests(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	DeleteSessionsByIDs(ctx context.Context, ids []uuid.UUID) error

	// Lịch theo khung chương trình (schedule_repository_plan.go).
	RunInClassSessionLock(ctx context.Context, classID uuid.UUID, fn func(txCtx context.Context) error) error
	CourseLessonsInOrder(ctx context.Context, courseID uuid.UUID) ([]CourseLessonRef, error)
	LessonRefs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]CourseLessonRef, error)
	LessonCourseIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error)
	ClassHasSchedulePlan(ctx context.Context, classID uuid.UUID, from time.Time) (bool, error)
	CreateScheduleInTx(ctx context.Context, schedule *model.ClassSchedule) error
	CreateNumberedSessionInTx(ctx context.Context, session *model.ClassSession) error
	LockSessionForUpdate(ctx context.Context, sessionID uuid.UUID) (*model.ClassSession, error)
	HasMakeupFor(ctx context.Context, sessionID uuid.UUID) (bool, error)
	SessionSubstitutes(ctx context.Context, sessionIDs []uuid.UUID) ([]uuid.UUID, error)
	ActiveParentsOf(ctx context.Context, studentIDs []uuid.UUID) ([]ParentChild, error)
	MaterializedSchedules(ctx context.Context, classIDs []uuid.UUID) ([]model.ClassSchedule, error)
	ActiveSessionDatesBySchedule(ctx context.Context, scheduleIDs []uuid.UUID, from, to string) (map[uuid.UUID]map[string]bool, error)
	SetSessionLesson(ctx context.Context, sessionID uuid.UUID, lessonID, sectionID *uuid.UUID) error
	LessonSessionsAfter(ctx context.Context, classID uuid.UUID, date time.Time, start model.TimeOfDay, excludeID uuid.UUID) ([]model.ClassSession, error)
	LastActiveSession(ctx context.Context, classID uuid.UUID) (*model.ClassSession, error)
	CancelledSlotOnDate(ctx context.Context, classID, scheduleID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error)
	ExtendClassPlanTo(ctx context.Context, classID uuid.UUID, date time.Time) error
	SetClassDates(ctx context.Context, classID uuid.UUID, start, end time.Time) error
	ClassAudience(ctx context.Context, classID uuid.UUID) (teachers, students []uuid.UUID, err error)
	TeacherHasOverlappingSession(ctx context.Context, teacherID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error)

	// SessionAttendance
	CreateAttendance(ctx context.Context, attendance *model.SessionAttendance) error
	BulkCreateAttendance(ctx context.Context, attendances []model.SessionAttendance) error
	GetAttendanceByID(ctx context.Context, id uuid.UUID) (*model.SessionAttendance, error)
	GetAttendancesBySessionID(ctx context.Context, sessionID uuid.UUID) ([]model.SessionAttendance, error)
	UpdateAttendance(ctx context.Context, attendance *model.SessionAttendance) error
	GetStudentAttendanceHistory(ctx context.Context, studentID uuid.UUID, page, pageSize int) ([]model.SessionAttendance, int64, error)
	// CountStudentAttendanceByStatus (QA5 Q5-PG-01): số bản ghi điểm danh của học sinh theo trạng thái, trên TOÀN BỘ
	// bản ghi (không theo trang).
	CountStudentAttendanceByStatus(ctx context.Context, studentID uuid.UUID) (map[model.AttendanceStatus]int, error)
	// FindTeacherScheduleOverlaps: lịch tuần đang hoạt động của các lớp active KHÁC mà
	// giảng viên của lớp này cũng dạy, trùng thứ + giờ + khoảng hiệu lực với sch. Tạo/sửa lịch bị chặn (409) khi có.
	FindTeacherScheduleOverlaps(ctx context.Context, sch *model.ClassSchedule) ([]TeacherScheduleOverlap, error)
	GetAttendanceBySessionAndStudent(ctx context.Context, sessionID, studentID uuid.UUID) (*model.SessionAttendance, error)
	TeacherCanManageSession(ctx context.Context, sessionID, teacherID uuid.UUID) (bool, error)
	StudentCanAttendSession(ctx context.Context, sessionID, studentID uuid.UUID) (bool, error)

	// ReminderSetting
	GetReminderSettings(ctx context.Context, userID uuid.UUID) ([]model.ReminderSetting, error)
	UpsertReminderSetting(ctx context.Context, setting *model.ReminderSetting, isEnabled *bool) error

	// Timetable
	GetStudentClassIDs(ctx context.Context, studentID uuid.UUID) ([]uuid.UUID, error)
	GetTeacherClassIDs(ctx context.Context, teacherID uuid.UUID) ([]uuid.UUID, error)
	// GetTeacherScheduleClassIDs: như GetTeacherClassIDs nhưng bỏ lớp đã lưu trữ (thời khoá biểu giảng viên).
	GetTeacherScheduleClassIDs(ctx context.Context, teacherID uuid.UUID) ([]uuid.UUID, error)
	// GetTeacherClassRoles: vai (primary/assistant) của giảng viên ở từng lớp được phân công.
	GetTeacherClassRoles(ctx context.Context, teacherID uuid.UUID) (map[uuid.UUID]string, error)
	// GetTeacherClassRole: vai của giảng viên ở một lớp; "" khi không được phân công.
	GetTeacherClassRole(ctx context.Context, classID, teacherID uuid.UUID) (string, error)
	// GetSubstituteSessionsByDateRange: buổi chưa huỷ trong [startDate, endDate] mà giảng viên được chỉ định dạy thay.
	GetSubstituteSessionsByDateRange(ctx context.Context, teacherID uuid.UUID, startDate, endDate string) ([]model.ClassSession, error)
	// GetSessionAttendanceProgress: số học viên đang học và số đã có dòng điểm danh của từng buổi.
	GetSessionAttendanceProgress(ctx context.Context, sessionIDs []uuid.UUID) (map[uuid.UUID]SessionAttendanceProgress, error)
	// FindSessionByScheduleAndDate: buổi (kể cả đã huỷ) sinh từ lịch lặp vào đúng ngày đó; nil khi chưa có.
	FindSessionByScheduleAndDate(ctx context.Context, scheduleID uuid.UUID, date time.Time) (*model.ClassSession, error)
	// CreateScheduleOccurrence tạo buổi cho một ngày của lịch lặp đúng một lần: hai lời gọi đồng thời cùng (lịch, ngày)
	// chỉ một bên tạo, bên kia nhận lại buổi đã có (created=false). Buổi lẻ cùng lớp, cùng ngày, đúng khung giờ của lịch
	// mà chưa gắn lịch nào được gắn vào lịch này thay vì tạo trùng. beforeCreate (nếu có) chạy ngay trước khi tạo mới.
	CreateScheduleOccurrence(ctx context.Context, session *model.ClassSession, beforeCreate func(ctx context.Context) error) (*model.ClassSession, bool, error)
	GetSchedulesByClassIDs(ctx context.Context, classIDs []uuid.UUID) ([]model.ClassSchedule, error)
	FilterClassIDsByOrganization(ctx context.Context, classIDs []uuid.UUID, filter dto.TimetableOrgFilter) ([]uuid.UUID, error)
	GetClassOrganizations(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]ClassOrganization, error)
	GetClassMainTeacherNames(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]string, error)
	// GetClassTimetableAudience: id mọi giảng viên và học viên gắn với lớp (mọi trạng thái, để người vừa rời lớp cũng được tính) và
	// tổ chức của lớp (nil = lớp cá nhân). Dùng để xoá cache thời khoá biểu khi lịch của lớp đổi.
	GetClassTimetableAudience(ctx context.Context, classID uuid.UUID) (userIDs []uuid.UUID, orgID *uuid.UUID, err error)
	GetClassNames(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]ClassNames, error)
	GetCalendarLivestreamsByClassIDs(ctx context.Context, classIDs []uuid.UUID) ([]model.LivestreamSession, error)
	// GetUserDisplayNames: tên hiển thị (full_name, không có thì user_name) của các tài khoản chưa xoá mềm; id không có thì vắng trong map.
	GetUserDisplayNames(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error)
}

type ScheduleRepository struct {
	db *gorm.DB
}

func NewScheduleRepository(db *gorm.DB) *ScheduleRepository {
	return &ScheduleRepository{db: db}
}

// ============================================================================
// CLASS SCHEDULE
// ============================================================================

func (r *ScheduleRepository) CreateSchedule(ctx context.Context, schedule *model.ClassSchedule) error {
	return r.db.WithContext(ctx).Create(schedule).Error
}

func (r *ScheduleRepository) GetScheduleByID(ctx context.Context, id uuid.UUID) (*model.ClassSchedule, error) {
	var schedule model.ClassSchedule
	err := r.db.WithContext(ctx).Preload("Class").First(&schedule, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &schedule, nil
}

func (r *ScheduleRepository) GetSchedulesByClassID(ctx context.Context, classID uuid.UUID) ([]model.ClassSchedule, error) {
	var schedules []model.ClassSchedule
	err := r.db.WithContext(ctx).
		Where("class_id = ?", classID).
		Order("day_of_week ASC, start_time ASC").
		Find(&schedules).Error
	return schedules, err
}

func (r *ScheduleRepository) UpdateSchedule(ctx context.Context, schedule *model.ClassSchedule) error {
	// r.conn: chạy trong transaction của ctx nếu có (sửa lịch lan sang các buổi dưới khoá của lớp), không thì r.db.
	return r.conn(ctx).Omit(clause.Associations).Save(schedule).Error
}

// LockScheduleForUpdate đọc lại dòng lịch tuần và khoá nó (SELECT ... FOR UPDATE) trong transaction của ctx. nil khi không có.
func (r *ScheduleRepository) LockScheduleForUpdate(ctx context.Context, id uuid.UUID) (*model.ClassSchedule, error) {
	var schedules []model.ClassSchedule
	if err := r.conn(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Limit(1).Find(&schedules).Error; err != nil {
		return nil, err
	}
	if len(schedules) == 0 {
		return nil, nil
	}
	return &schedules[0], nil
}

func (r *ScheduleRepository) DeleteSchedule(ctx context.Context, id uuid.UUID) error {
	return r.conn(ctx).Delete(&model.ClassSchedule{}, "id = ?", id).Error
}

// ============================================================================
// CLASS SESSION
// ============================================================================

func (r *ScheduleRepository) CreateSession(ctx context.Context, session *model.ClassSession) error {
	return r.db.WithContext(ctx).Create(session).Error
}

func (r *ScheduleRepository) GetSessionByID(ctx context.Context, id uuid.UUID) (*model.ClassSession, error) {
	var session model.ClassSession
	err := r.db.WithContext(ctx).
		Preload("Class").
		Preload("Schedule").
		First(&session, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &session, nil
}

// SessionListOptions (QA8 T06, C21): cách sắp xếp/chọn trang của danh sách buổi học một lớp. Mặc định (zero value) giữ nguyên
// hành vi cũ: ngày tăng dần, đúng trang `page` được hỏi.
type SessionListOptions struct {
	Desc        bool // ngày giảm dần (buổi gần nhất trước)
	AroundToday bool // bỏ qua `page`, trả trang chứa buổi đầu tiên không nằm trước hôm nay theo thứ tự đang chọn
}

// sessionListTimezone: hôm nay tính theo giờ Việt Nam, cùng múi giờ DSN và cột `date` của buổi học.
const sessionListTimezone = "Asia/Ho_Chi_Minh"

// GetSessionsByClassID trả (buổi học của trang, tổng số, trang thực sự trả). Trang thực trả khác `page` chỉ khi AroundToday.
func (r *ScheduleRepository) GetSessionsByClassID(ctx context.Context, classID uuid.UUID, page, pageSize int, opts SessionListOptions) ([]model.ClassSession, int64, int, error) {
	var sessions []model.ClassSession
	var total int64

	query := r.db.WithContext(ctx).Model(&model.ClassSession{}).Where("class_id = ?", classID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, 0, err
	}

	if opts.AroundToday {
		// Số buổi đứng TRƯỚC mốc hôm nay theo thứ tự đang chọn = vị trí buổi đầu tiên không nằm trước hôm nay.
		cmp := "date < (now() AT TIME ZONE ?)::date"
		if opts.Desc {
			cmp = "date > (now() AT TIME ZONE ?)::date"
		}
		var before int64
		if err := r.db.WithContext(ctx).Model(&model.ClassSession{}).
			Where("class_id = ?", classID).Where(cmp, sessionListTimezone).Count(&before).Error; err != nil {
			return nil, 0, 0, err
		}
		page = int(before)/pageSize + 1
		if last := int((total + int64(pageSize) - 1) / int64(pageSize)); last >= 1 && page > last {
			page = last // mọi buổi đã qua: trang cuối
		}
	}

	order := "date ASC, start_time ASC"
	if opts.Desc {
		order = "date DESC, start_time DESC"
	}
	err := query.
		Order(order).
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&sessions).Error
	return sessions, total, page, err
}

func (r *ScheduleRepository) GetSessionsByDateRange(ctx context.Context, classID uuid.UUID, startDate, endDate string) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Where("class_id = ? AND date >= ? AND date <= ?", classID, startDate, endDate).
		Order("date ASC, start_time ASC").
		Find(&sessions).Error
	return sessions, err
}

// GetSessionsByClassIDsAndDateRange: buổi học cụ thể chưa huỷ của nhiều lớp trong [startDate, endDate]
// (YYYY-MM-DD, gồm cả hai đầu), kèm tên lớp — cho GET /me/timetable?sessions_from&sessions_to.
func (r *ScheduleRepository) GetSessionsByClassIDsAndDateRange(ctx context.Context, classIDs []uuid.UUID, startDate, endDate string) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Preload("Class").Preload("LivestreamSession").
		Where("class_id IN ? AND date >= ? AND date <= ? AND status <> ?", classIDs, startDate, endDate, model.SessionCancelled).
		Order("date ASC, start_time ASC").
		Find(&sessions).Error
	return sessions, err
}

// GetCancelledScheduledSessions: buổi ĐÃ HUỶ sinh từ một lịch lặp (schedule_id != NULL) của nhiều lớp trong
// [startDate, endDate]. GetSessionsByClassIDsAndDateRange loại buổi huỷ nên web không thể biết ngày nào của lịch lặp
// đã không còn buổi học; danh sách này cho nó biết để không vẽ lại ngày đó theo giờ lặp gốc.
func (r *ScheduleRepository) GetCancelledScheduledSessions(ctx context.Context, classIDs []uuid.UUID, startDate, endDate string) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Where("class_id IN ? AND date >= ? AND date <= ? AND status = ? AND schedule_id IS NOT NULL", classIDs, startDate, endDate, model.SessionCancelled).
		Order("date ASC").
		Find(&sessions).Error
	return sessions, err
}

// UpdateSession ghi ĐÚNG các cột người gọi đã sửa (tên cột DB), không Save cả hàng: struct đọc trước đó có thể đã cũ
// (job phòng live vừa gắn livestream_session_id, hoặc vừa chốt completed), Save cả hàng sẽ xoá/hoàn tác các ghi đó.
// Không truyền cột nào là lỗi lập trình (gọi kiểu Save cũ), trả lỗi thay vì lặng lẽ không ghi.
func (r *ScheduleRepository) UpdateSession(ctx context.Context, session *model.ClassSession, columns ...string) error {
	if len(columns) == 0 {
		return errors.New("UpdateSession: no columns to update")
	}
	session.UpdatedAt = time.Now()
	// r.conn: chạy trong transaction của ctx nếu có (vd. huỷ buổi dưới khoá của lớp), không thì r.db.
	cols := append(append([]string{}, columns...), "updated_at")
	if err := r.conn(ctx).Model(session).Select(cols).Omit(clause.Associations).Updates(session).Error; err != nil {
		return err
	}
	// Chốt completed bằng tay: ghi người dạy thật khi buổi đã qua giờ kết thúc; đưa về scheduled thì xoá để ghi lại sau.
	for _, c := range columns {
		if c != "status" {
			continue
		}
		switch session.Status {
		case model.SessionCompleted:
			return StampEndedSessionTaughtBy(r.conn(ctx), session.ID)
		case model.SessionScheduled:
			return ClearSessionTaughtBy(r.conn(ctx), session.ID)
		}
	}
	return nil
}

func (r *ScheduleRepository) DeleteSession(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Delete(&model.ClassSession{}, "id = ?", id).Error
}

func (r *ScheduleRepository) GetUpcomingSessions(ctx context.Context, classID uuid.UUID, limit int) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	// QA4-N12: caller (lịch con của phụ huynh) đọc sess.Class.Name và sess.Schedule.Room; thiếu Preload
	// thì class_name/room luôn rỗng.
	err := r.db.WithContext(ctx).
		Preload("Class").Preload("Schedule").
		Where("class_id = ? AND status = 'scheduled' AND date >= CURRENT_DATE", classID).
		Order("date ASC, start_time ASC").
		Limit(limit).
		Find(&sessions).Error
	return sessions, err
}

// UpcomingSessionsQuery: tham số của ListUpcomingSessionsForClasses. Now là thời điểm hiện tại theo giờ của buổi học (giờ VN):
// buổi trước ngày Now, và buổi trong ngày Now đã qua giờ kết thúc, không còn "sắp tới" (cột status vẫn là scheduled).
type UpcomingSessionsQuery struct {
	Now    time.Time
	From   time.Time // ngày bắt đầu (bị nâng lên ngày Now nếu sớm hơn)
	To     time.Time // ngày kết thúc, zero = không giới hạn
	Limit  int
	Offset int
}

func (r *ScheduleRepository) ListUpcomingSessionsForClasses(ctx context.Context, classIDs []uuid.UUID, q UpcomingSessionsQuery) ([]model.ClassSession, int64, error) {
	if len(classIDs) == 0 {
		return []model.ClassSession{}, 0, nil
	}
	today := q.Now.Format("2006-01-02")
	from := today
	if !q.From.IsZero() && q.From.Format("2006-01-02") > today {
		from = q.From.Format("2006-01-02")
	}
	query := r.db.WithContext(ctx).Model(&model.ClassSession{}).
		Where("class_id IN ? AND status = 'scheduled' AND date >= ?", classIDs, from).
		Where("NOT (date = ? AND end_time <= ?)", today, q.Now.Format("15:04:05"))
	if !q.To.IsZero() {
		query = query.Where("date <= ?", q.To.Format("2006-01-02"))
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var sessions []model.ClassSession
	err := query.Preload("Class").Preload("Schedule").Preload("Substitute").
		Order("date ASC, start_time ASC, id ASC").Limit(q.Limit).Offset(q.Offset).
		Find(&sessions).Error
	return sessions, total, err
}

func (r *ScheduleRepository) ClassPrimaryTeachers(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]model.User, error) {
	return NewParentChildReadRepository(r.db).PrimaryTeachers(ctx, classIDs)
}

// HasOverlappingSession (B-10): có buổi chưa huỷ nào cùng ngày, giao khoảng [start, end) với buổi
// mới hay không — tính buổi của chính lớp này VÀ buổi của mọi lớp khác có chung giảng viên với lớp
// này (một giảng viên không dạy hai nơi cùng lúc). Giao khoảng nửa mở: buổi 19:00-20:00 và buổi
// 20:00-21:00 liền nhau không bị coi là trùng.
func (r *ScheduleRepository) HasOverlappingSession(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay, excludeID *uuid.UUID) (bool, error) {
	q := r.overlappingSessionsQuery(ctx, classID, date, start, end)
	if excludeID != nil {
		q = q.Where("cs.id <> ?", *excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// HasOverlappingWeeklyOccurrence: cùng phạm vi lớp/giảng viên với HasOverlappingSession, nhưng xét lịch lặp tuần còn hiệu lực
// (chưa xoá, đang bật, không phải lịch đã "Xác nhận lịch" — mọi buổi của nó đã có trong class_sessions) có buổi rơi vào
// ngày này mà buổi đó chưa được sinh. Ngày đã có buổi của lịch đó (kể cả buổi đã huỷ hay đã dời) thì không còn buổi ma:
// buổi thật đã được HasOverlappingSession xét.
func (r *ScheduleRepository) HasOverlappingWeeklyOccurrence(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error) {
	var count int64
	err := r.overlappingWeeklyQuery(ctx, classID, date, start, end).Count(&count).Error
	return count > 0, err
}

// ============================================================================
// SESSION ATTENDANCE
// ============================================================================

func (r *ScheduleRepository) CreateAttendance(ctx context.Context, attendance *model.SessionAttendance) error {
	return r.db.WithContext(ctx).Create(attendance).Error
}

func (r *ScheduleRepository) BulkCreateAttendance(ctx context.Context, attendances []model.SessionAttendance) error {
	return r.db.WithContext(ctx).Create(&attendances).Error
}

func (r *ScheduleRepository) GetAttendanceByID(ctx context.Context, id uuid.UUID) (*model.SessionAttendance, error) {
	var att model.SessionAttendance
	err := r.db.WithContext(ctx).Preload("Student").First(&att, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &att, nil
}

func (r *ScheduleRepository) GetAttendancesBySessionID(ctx context.Context, sessionID uuid.UUID) ([]model.SessionAttendance, error) {
	var atts []model.SessionAttendance
	err := r.db.WithContext(ctx).
		Preload("Student").
		Where("session_id = ?", sessionID).
		Order("created_at ASC").
		Find(&atts).Error
	return atts, err
}

func (r *ScheduleRepository) UpdateAttendance(ctx context.Context, attendance *model.SessionAttendance) error {
	return r.db.WithContext(ctx).Save(attendance).Error
}

func (r *ScheduleRepository) GetStudentAttendanceHistory(ctx context.Context, studentID uuid.UUID, page, pageSize int) ([]model.SessionAttendance, int64, error) {
	var atts []model.SessionAttendance
	var total int64

	// QA6 review L5: tổng và trang dùng CÙNG phép JOIN (trước đây tổng đếm trước JOIN nên lệch khi dòng class_sessions không còn).
	query := r.db.WithContext(ctx).Model(&model.SessionAttendance{}).
		Joins("JOIN class_sessions cs ON cs.id = session_attendances.session_id").
		Where("session_attendances.student_id = ?", studentID)
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// QA6-PG-07: mới nhất theo NGÀY BUỔI HỌC (không phải lúc ghi điểm danh), cùng ngày thì theo giờ bắt đầu, rồi id để trang
	// offset không xáo trộn khi trùng khoá. JOIN thô nên buổi đã xoá mềm vẫn có ngày để xếp.
	// QA6-L5: preload Unscoped để buổi/lớp đã xoá mềm vẫn trả "Buổi N" và tên lớp thay vì "Buổi 0" rỗng.
	unscoped := func(db *gorm.DB) *gorm.DB { return db.Unscoped() }
	offset := (page - 1) * pageSize
	err := query.
		Preload("Session", unscoped).
		Preload("Session.Class", unscoped).
		Order("cs.date DESC, cs.start_time DESC, session_attendances.id DESC").
		Offset(offset).
		Limit(pageSize).
		Find(&atts).Error
	return atts, total, err
}

func (r *ScheduleRepository) CountStudentAttendanceByStatus(ctx context.Context, studentID uuid.UUID) (map[model.AttendanceStatus]int, error) {
	var rows []struct {
		Status model.AttendanceStatus
		N      int
	}
	// LOW-1 (review 261129): cùng JOIN với GetStudentAttendanceHistory, để thống kê (stats.total_sessions) khớp tổng
	// phân trang. Không JOIN thì điểm danh của buổi đã bị xoá cứng vẫn được đếm ở đây mà không có trong danh sách.
	err := r.db.WithContext(ctx).Model(&model.SessionAttendance{}).
		Joins("JOIN class_sessions cs ON cs.id = session_attendances.session_id").
		Select("session_attendances.status, COUNT(*) AS n").
		Where("session_attendances.student_id = ?", studentID).
		Group("session_attendances.status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[model.AttendanceStatus]int, len(rows))
	for _, row := range rows {
		out[row.Status] = row.N
	}
	return out, nil
}

// TeacherScheduleOverlap: một lịch tuần của lớp khác trùng với lịch đang tạo/sửa.
type TeacherScheduleOverlap struct {
	ClassID   uuid.UUID
	ClassName string
	DayOfWeek int
	StartTime model.TimeOfDay
	EndTime   model.TimeOfDay
}

func (r *ScheduleRepository) FindTeacherScheduleOverlaps(ctx context.Context, sch *model.ClassSchedule) ([]TeacherScheduleOverlap, error) {
	q := r.conn(ctx).
		Table("class_schedules AS cs").
		Select("cs.class_id AS class_id, c.name AS class_name, cs.day_of_week AS day_of_week, cs.start_time AS start_time, cs.end_time AS end_time").
		Joins("JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL AND c.status = 'active'").
		Where("cs.deleted_at IS NULL AND cs.is_active = TRUE AND cs.class_id <> ? AND cs.day_of_week = ?", sch.ClassID, sch.DayOfWeek).
		// Giao khoảng nửa mở: 19:00-20:00 và 20:00-21:00 liền nhau không trùng (cùng quy ước HasOverlappingSession).
		Where("cs.start_time < ?::time AND cs.end_time > ?::time", string(sch.EndTime), string(sch.StartTime)).
		// Khoảng hiệu lực [from, until] của hai lịch phải giao nhau (until NULL = không giới hạn).
		Where("(cs.effective_until IS NULL OR cs.effective_until >= ?::date)", sch.EffectiveFrom.Format("2006-01-02")).
		Where(`cs.class_id IN (
			SELECT tc2.class_id FROM teacher_classes tc2
			WHERE tc2.teacher_id IN (SELECT tc1.teacher_id FROM teacher_classes tc1 WHERE tc1.class_id = ?))`, sch.ClassID).
		Order("c.name, cs.start_time")
	if sch.EffectiveUntil != nil {
		q = q.Where("cs.effective_from <= ?::date", sch.EffectiveUntil.Format("2006-01-02"))
	}
	var out []TeacherScheduleOverlap
	if err := q.Scan(&out).Error; err != nil {
		return nil, err
	}
	return out, nil
}

func (r *ScheduleRepository) GetAttendanceBySessionAndStudent(ctx context.Context, sessionID, studentID uuid.UUID) (*model.SessionAttendance, error) {
	var att model.SessionAttendance
	err := r.db.WithContext(ctx).
		Where("session_id = ? AND student_id = ?", sessionID, studentID).
		First(&att).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &att, nil
}

func (r *ScheduleRepository) TeacherCanManageSession(ctx context.Context, sessionID, teacherID uuid.UUID) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Table("teacher_classes AS tc").
		Joins("JOIN class_sessions AS cs ON cs.class_id = tc.class_id").
		Where("cs.id = ? AND tc.teacher_id = ?", sessionID, teacherID).
		Count(&count).Error
	return count > 0, err
}

func (r *ScheduleRepository) StudentCanAttendSession(ctx context.Context, sessionID, studentID uuid.UUID) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).
		Table("student_classes AS sc").
		Joins("JOIN class_sessions AS cs ON cs.class_id = sc.class_id").
		Where("cs.id = ? AND sc.student_id = ? AND sc.status = ?", sessionID, studentID, "active").
		Count(&count).Error
	return count > 0, err
}

// ============================================================================
// REMINDER SETTING
// ============================================================================

func (r *ScheduleRepository) GetReminderSettings(ctx context.Context, userID uuid.UUID) ([]model.ReminderSetting, error) {
	var settings []model.ReminderSetting
	err := r.db.WithContext(ctx).Where("user_id = ?", userID).Find(&settings).Error
	return settings, err
}

// UpsertReminderSetting ghi (user_id, event_type) bằng MỘT câu INSERT ... ON CONFLICT DO UPDATE ... RETURNING. Không
// dùng Create/Assign(struct) của GORM: cột is_enabled có default:true nên GORM thay false (zero value) bằng giá trị
// mặc định khi INSERT và bỏ qua nó khi Assign, khiến tắt nhắc lịch từng bị lưu và trả lại thành true. isEnabled = nil
// (client không gửi): dòng mới bật, dòng đã có GIỮ giá trị đang lưu. RETURNING nạp lại dòng thật vào setting.
func (r *ScheduleRepository) UpsertReminderSetting(ctx context.Context, setting *model.ReminderSetting, isEnabled *bool) error {
	return r.db.WithContext(ctx).Raw(`INSERT INTO reminder_settings
		(user_id, event_type, remind_before_minutes, channels, is_enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, COALESCE(CAST(? AS boolean), true), NOW(), NOW())
		ON CONFLICT (user_id, event_type) DO UPDATE SET
			remind_before_minutes = EXCLUDED.remind_before_minutes,
			channels = EXCLUDED.channels,
			is_enabled = COALESCE(CAST(? AS boolean), reminder_settings.is_enabled),
			updated_at = NOW()
		RETURNING id, user_id, event_type, remind_before_minutes, channels, is_enabled, created_at, updated_at`,
		setting.UserID, setting.EventType, setting.RemindBeforeMinutes, setting.Channels, isEnabled, isEnabled).
		Scan(setting).Error
}

// ============================================================================
// TIMETABLE HELPERS
// ============================================================================

// GetStudentClassIDs: lớp học viên đang học và được phép hiện trên lịch (thời khoá biểu, lịch của con phụ huynh). Lớp gắn khoá chỉ
// hiện khi khoá là khoá theo lớp (cohort) VÀ học viên còn ghi danh khoá đó (chưa xoá, chưa hết hạn): khoá tự học không có lớp,
// còn thành viên lớp không có ghi danh khoá thì không phải học viên của lớp đó. Lớp không gắn khoá (lớp cá nhân/tổ chức) không có
// khoá để kiểm nên giữ nguyên.
func (r *ScheduleRepository) GetStudentClassIDs(ctx context.Context, studentID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).
		Table("student_classes").
		Where("student_id = ? AND status = ? AND "+scheduleClassIDCondition, studentID, "active").
		Where(`class_id IN (
			SELECT c.id FROM classes c
			WHERE c.course_id IS NULL OR (
				EXISTS (SELECT 1 FROM courses co WHERE co.id = c.course_id AND co.delivery_mode = 'cohort')
				AND EXISTS (SELECT 1 FROM enrollments e
					WHERE e.course_id = c.course_id AND e.user_id = student_classes.student_id AND e.deleted_at IS NULL
					AND (e.expires_at IS NULL OR e.expires_at > NOW())))
		)`).
		Pluck("class_id", &ids).Error
	return ids, err
}

func (r *ScheduleRepository) GetTeacherClassIDs(ctx context.Context, teacherID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).
		Table("teacher_classes").
		Where("teacher_id = ? AND "+liveClassIDCondition, teacherID).
		Pluck("class_id", &ids).Error
	return ids, err
}

func (r *ScheduleRepository) GetTeacherScheduleClassIDs(ctx context.Context, teacherID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).
		Table("teacher_classes").
		Where("teacher_id = ? AND "+scheduleClassIDCondition, teacherID).
		Pluck("class_id", &ids).Error
	return ids, err
}

// liveClassIDCondition: chỉ lớp chưa xoá mềm. Lớp đã xoá vẫn còn dòng teacher_classes/student_classes; trước đây lịch và
// buổi của nó lọt vào thời khoá biểu với class_name rỗng (Preload("Class") bỏ qua lớp đã xoá).
const liveClassIDCondition = "class_id IN (SELECT id FROM classes WHERE deleted_at IS NULL)"

// scheduleClassIDCondition: như liveClassIDCondition, bỏ thêm lớp đã lưu trữ. Dùng cho lịch (thời khoá biểu, lịch của con,
// kiểm trùng lịch): chi tiết buổi đã chặn lớp lưu trữ (ScheduleService.classArchived) nhưng thời khoá biểu vẫn hiện buổi của
// nó (Discord bug-report). Danh sách đơn xin nghỉ của giảng viên vẫn dùng liveClassIDCondition để giữ đơn của lớp đã lưu trữ.
const scheduleClassIDCondition = "class_id IN (SELECT id FROM classes WHERE deleted_at IS NULL AND status <> 'archived')"

// ClassNames: tên lớp và tên khoá (nếu lớp gắn khoá còn sống) để gắn vào thời khoá biểu.
type ClassNames struct {
	ClassName  string
	CourseName *string
}

// GetClassNames: tên lớp + tên khoá của từng lớp chưa xoá trong classIDs, một truy vấn.
func (r *ScheduleRepository) GetClassNames(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]ClassNames, error) {
	out := make(map[uuid.UUID]ClassNames, len(classIDs))
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ID         uuid.UUID
		ClassName  string
		CourseName *string
	}
	err := r.db.WithContext(ctx).Raw(`SELECT c.id, c.name AS class_name, co.title AS course_name
		FROM classes c LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL
		WHERE c.id IN ? AND c.deleted_at IS NULL`, classIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = ClassNames{ClassName: row.ClassName, CourseName: row.CourseName}
	}
	return out, nil
}

// FilterClassIDsByOrganization: giữ lại các lớp trong classIDs khớp bộ lọc nguồn lớp, lọc bằng SQL trên
// classes.organization_id. Bộ lọc rỗng trả nguyên classIDs.
func (r *ScheduleRepository) FilterClassIDsByOrganization(ctx context.Context, classIDs []uuid.UUID, filter dto.TimetableOrgFilter) ([]uuid.UUID, error) {
	if len(classIDs) == 0 || (filter.OrganizationID == nil && !filter.PersonalOnly) {
		return classIDs, nil
	}
	q := r.db.WithContext(ctx).Table("classes").Where("id IN ? AND deleted_at IS NULL", classIDs)
	if filter.OrganizationID != nil {
		q = q.Where("organization_id = ?", *filter.OrganizationID)
	} else {
		q = q.Where("organization_id IS NULL")
	}
	var ids []uuid.UUID
	err := q.Pluck("id", &ids).Error
	return ids, err
}

// ClassOrganization: tổ chức sở hữu một lớp. ID nil = lớp cá nhân; Name nil khi tổ chức đã xoá mềm.
type ClassOrganization struct {
	ID   *uuid.UUID
	Name *string
}

// GetClassOrganizations: tổ chức sở hữu từng lớp trong classIDs, một truy vấn cho cả danh sách.
func (r *ScheduleRepository) GetClassOrganizations(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]ClassOrganization, error) {
	out := make(map[uuid.UUID]ClassOrganization, len(classIDs))
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ID               uuid.UUID
		OrganizationID   *uuid.UUID
		OrganizationName *string
	}
	err := r.db.WithContext(ctx).
		Table("classes AS c").
		Select("c.id, c.organization_id, o.name AS organization_name").
		Joins("LEFT JOIN organizations o ON o.id = c.organization_id AND o.deleted_at IS NULL").
		Where("c.id IN ?", classIDs).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = ClassOrganization{ID: row.OrganizationID, Name: row.OrganizationName}
	}
	return out, nil
}

// GetClassMainTeacherNames (QA5 R3): tên hiển thị của giảng viên chính (teacher_classes.role = 'primary') của
// từng lớp trong classIDs, một truy vấn cho cả danh sách. Nhiều giảng viên chính thì lấy người được gán sớm
// nhất. Lớp không có giảng viên chính (hoặc tài khoản đã xoá mềm) không có khoá trong map.
func (r *ScheduleRepository) GetClassMainTeacherNames(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(classIDs))
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ClassID  uuid.UUID
		FullName *string
		UserName string
	}
	err := r.db.WithContext(ctx).
		Table("teacher_classes AS tc").
		Select("DISTINCT ON (tc.class_id) tc.class_id, u.full_name, u.user_name").
		Joins("JOIN users u ON u.id = tc.teacher_id AND u.deleted_at IS NULL").
		Where("tc.class_id IN ? AND tc.role = ?", classIDs, "primary").
		Order("tc.class_id, tc.assigned_at ASC, tc.id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		name := row.UserName
		if row.FullName != nil && strings.TrimSpace(*row.FullName) != "" {
			name = *row.FullName
		}
		out[row.ClassID] = name
	}
	return out, nil
}

func (r *ScheduleRepository) GetClassTimetableAudience(ctx context.Context, classID uuid.UUID) ([]uuid.UUID, *uuid.UUID, error) {
	var class struct{ OrganizationID *uuid.UUID }
	if err := r.db.WithContext(ctx).Unscoped().Table("classes").Select("organization_id").Where("id = ?", classID).Scan(&class).Error; err != nil {
		return nil, nil, err
	}
	orgID := class.OrganizationID
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`SELECT teacher_id FROM teacher_classes WHERE class_id = @c
		UNION SELECT student_id FROM student_classes WHERE class_id = @c`, map[string]interface{}{"c": classID}).Scan(&ids).Error
	return ids, orgID, err
}

func (r *ScheduleRepository) GetSchedulesByClassIDs(ctx context.Context, classIDs []uuid.UUID) ([]model.ClassSchedule, error) {
	var schedules []model.ClassSchedule
	err := r.db.WithContext(ctx).
		Preload("Class").
		Where("class_id IN ? AND is_active = true", classIDs).
		Order("day_of_week ASC, start_time ASC").
		Find(&schedules).Error
	return schedules, err
}

// Parent calendar reads schedule fields only; no room token or meeting permissions are issued.
func (r *ScheduleRepository) GetCalendarLivestreamsByClassIDs(ctx context.Context, classIDs []uuid.UUID) ([]model.LivestreamSession, error) {
	var sessions []model.LivestreamSession
	err := r.db.WithContext(ctx).Model(&model.LivestreamSession{}).Preload("Class").
		Where("class_id IN ? AND scheduled_at IS NOT NULL AND status != ?", classIDs, "cancelled").
		Where("EXISTS (SELECT 1 FROM classes c WHERE c.id = livestream_sessions.class_id AND c.deleted_at IS NULL AND c.status = 'active')").
		Order("scheduled_at").Find(&sessions).Error
	return sessions, err
}

func (r *ScheduleRepository) GetUserDisplayNames(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ID       uuid.UUID
		FullName *string
		UserName string
	}
	if err := r.db.WithContext(ctx).Table("users").Select("id, full_name, user_name").
		Where("id IN ? AND deleted_at IS NULL", userIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		name := row.UserName
		if row.FullName != nil && strings.TrimSpace(*row.FullName) != "" {
			name = *row.FullName
		}
		out[row.ID] = name
	}
	return out, nil
}
