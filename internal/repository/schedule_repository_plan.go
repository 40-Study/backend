package repository

// schedule_repository_plan.go: truy vấn cho lịch theo khung chương trình (đề xuất/xác nhận lịch, buổi gắn bài, huỷ buổi dồn bài).
// Mọi hàm ghi dùng r.conn(ctx) nên chạy trong transaction của RunInClassSessionLock khi được gọi từ đó.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// CourseLessonRef: một bài của khoá theo thứ tự học (chương rồi bài, theo display_order).
type CourseLessonRef struct {
	ID           uuid.UUID
	Title        string
	SectionID    uuid.UUID
	SectionTitle string
}

// RunInClassSessionLock chạy fn trong MỘT transaction giữ khoá tạo buổi của lớp (chung với tạo lẻ, sinh hàng loạt, tạo từ lịch
// lặp). fn nhận ctx mang transaction; mọi hàm repository dùng r.conn(ctx) trong fn chạy trên chính transaction đó.
func (r *ScheduleRepository) RunInClassSessionLock(ctx context.Context, classID uuid.UUID, fn func(txCtx context.Context) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockClassSessionCreation(tx, classID); err != nil {
			return err
		}
		return fn(context.WithValue(ctx, txContextKey{}, tx))
	})
}

// CourseLessonsInOrder: bài của khoá theo thứ tự học. Chương đã xoá mềm không tính. Hoà display_order thì theo ngày tạo rồi id
// để thứ tự luôn xác định.
func (r *ScheduleRepository) CourseLessonsInOrder(ctx context.Context, courseID uuid.UUID) ([]CourseLessonRef, error) {
	var rows []CourseLessonRef
	err := r.conn(ctx).Raw(`SELECT l.id, l.title, s.id AS section_id, s.title AS section_title
		FROM lessons l JOIN sections s ON s.id = l.section_id AND s.deleted_at IS NULL
		WHERE s.course_id = ?
		ORDER BY s.display_order, s.created_at, s.id, l.display_order, l.created_at, l.id`, courseID).Scan(&rows).Error
	return rows, err
}

// LessonRefs: bài theo id (kèm chương), cho tên bài của buổi và kiểm bài thuộc khoá.
func (r *ScheduleRepository) LessonRefs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]CourseLessonRef, error) {
	out := make(map[uuid.UUID]CourseLessonRef, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		CourseLessonRef
		CourseID uuid.UUID
	}
	if err := r.conn(ctx).Raw(`SELECT l.id, l.title, s.id AS section_id, s.title AS section_title, s.course_id
		FROM lessons l JOIN sections s ON s.id = l.section_id AND s.deleted_at IS NULL
		WHERE l.id IN ?`, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.CourseLessonRef
	}
	return out, nil
}

// LessonCourseIDs: khoá của từng bài (bài không tồn tại hoặc chương đã xoá thì không có trong map).
func (r *ScheduleRepository) LessonCourseIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := make(map[uuid.UUID]uuid.UUID, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID       uuid.UUID
		CourseID uuid.UUID
	}
	if err := r.conn(ctx).Raw(`SELECT l.id, s.course_id FROM lessons l
		JOIN sections s ON s.id = l.section_id AND s.deleted_at IS NULL WHERE l.id IN ?`, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.CourseID
	}
	return out, nil
}

// ClassHasSchedulePlan: lớp đã có lịch tuần đang hoạt động còn hiệu lực từ ngày from (lịch đã hết hạn không tính), hoặc có buổi chưa
// huỷ từ ngày from trở đi.
func (r *ScheduleRepository) ClassHasSchedulePlan(ctx context.Context, classID uuid.UUID, from time.Time) (bool, error) {
	var n int64
	err := r.conn(ctx).Raw(`SELECT
		(SELECT COUNT(*) FROM class_schedules WHERE class_id = ? AND is_active AND deleted_at IS NULL
			AND (effective_until IS NULL OR effective_until >= ?::date)) +
		(SELECT COUNT(*) FROM class_sessions WHERE class_id = ? AND deleted_at IS NULL AND status <> ? AND date >= ?::date)`,
		classID, from.Format("2006-01-02"), classID, model.SessionCancelled, from.Format("2006-01-02")).Scan(&n).Error
	return n > 0, err
}

// CreateScheduleInTx tạo lịch tuần trên kết nối của ctx.
func (r *ScheduleRepository) CreateScheduleInTx(ctx context.Context, schedule *model.ClassSchedule) error {
	return r.conn(ctx).Create(schedule).Error
}

// CreateNumberedSessionInTx gán số buổi kế tiếp rồi tạo buổi. Chỉ gọi trong RunInClassSessionLock.
func (r *ScheduleRepository) CreateNumberedSessionInTx(ctx context.Context, session *model.ClassSession) error {
	return createNumberedSession(r.conn(ctx), session)
}

// LockSessionForUpdate đọc lại buổi và khoá dòng (SELECT ... FOR UPDATE) trong transaction của ctx. nil khi không có.
func (r *ScheduleRepository) LockSessionForUpdate(ctx context.Context, sessionID uuid.UUID) (*model.ClassSession, error) {
	var sessions []model.ClassSession
	if err := r.conn(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", sessionID).Limit(1).Find(&sessions).Error; err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, nil
	}
	return &sessions[0], nil
}

// UpdateSessionColumnsInTx chỉ ghi các cột đã đổi của buổi (không ghi đè cả dòng từ struct cũ) trên kết nối của ctx.
func (r *ScheduleRepository) UpdateSessionColumnsInTx(ctx context.Context, session *model.ClassSession, columns ...string) error {
	if len(columns) == 0 {
		return nil
	}
	cols := append(append([]string{}, columns...), "updated_at")
	return r.conn(ctx).Model(session).Select(cols).Omit(clause.Associations).Updates(session).Error
}

// HasMakeupFor: buổi đã huỷ này đã sinh buổi bù (bài đã dồn).
func (r *ScheduleRepository) HasMakeupFor(ctx context.Context, sessionID uuid.UUID) (bool, error) {
	var n int64
	err := r.conn(ctx).Model(&model.ClassSession{}).Where("makeup_for_session_id = ?", sessionID).Count(&n).Error
	return n > 0, err
}

// SetSessionLesson đổi bài của một buổi.
func (r *ScheduleRepository) SetSessionLesson(ctx context.Context, sessionID uuid.UUID, lessonID, sectionID *uuid.UUID) error {
	return r.conn(ctx).Model(&model.ClassSession{}).Where("id = ?", sessionID).
		Updates(map[string]interface{}{"lesson_id": lessonID, "section_id": sectionID}).Error
}

// LessonSessionsAfter: buổi chưa huỷ, có gắn bài, của lớp, bắt đầu SAU (date, start) và khác excludeID; theo thứ tự thời gian.
func (r *ScheduleRepository) LessonSessionsAfter(ctx context.Context, classID uuid.UUID, date time.Time, start model.TimeOfDay, excludeID uuid.UUID) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.conn(ctx).
		Where("class_id = ? AND id <> ? AND status <> ? AND lesson_id IS NOT NULL", classID, excludeID, model.SessionCancelled).
		Where("(date > ?::date OR (date = ?::date AND start_time > ?::time))", date.Format("2006-01-02"), date.Format("2006-01-02"), string(start)).
		Order("date ASC, start_time ASC, session_number ASC").
		Find(&sessions).Error
	return sessions, err
}

// LastActiveSession: buổi chưa huỷ muộn nhất của lớp (nil khi không có).
func (r *ScheduleRepository) LastActiveSession(ctx context.Context, classID uuid.UUID) (*model.ClassSession, error) {
	var sessions []model.ClassSession
	if err := r.conn(ctx).Where("class_id = ? AND status <> ?", classID, model.SessionCancelled).
		Order("date DESC, start_time DESC").Limit(1).Find(&sessions).Error; err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, nil
	}
	return &sessions[0], nil
}

// CancelledSlotOnDate: ngày date đã có buổi bị huỷ có chủ ý ở khung này: buổi huỷ của lịch scheduleID, hoặc bất kỳ buổi huỷ nào của
// lớp giao giờ [start, end) (buổi đã sửa giờ hay buổi lẻ không mang schedule_id). Không xếp buổi bù vào đó.
func (r *ScheduleRepository) CancelledSlotOnDate(ctx context.Context, classID, scheduleID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error) {
	var n int64
	err := r.conn(ctx).Model(&model.ClassSession{}).
		Where("date = ?::date AND status = ?", date.Format("2006-01-02"), model.SessionCancelled).
		Where("schedule_id = ? OR (class_id = ? AND start_time < ?::time AND end_time > ?::time)", scheduleID, classID, string(end), string(start)).
		Count(&n).Error
	return n > 0, err
}

// ExtendClassPlanTo kéo ngày kết thúc của lớp và hạn hiệu lực của các lịch tuần đang hoạt động (đã có hạn) tới ít nhất date.
func (r *ScheduleRepository) ExtendClassPlanTo(ctx context.Context, classID uuid.UUID, date time.Time) error {
	d := date.Format("2006-01-02")
	if err := r.conn(ctx).Exec(`UPDATE classes SET end_date = ?::date, updated_at = now()
		WHERE id = ? AND (end_date IS NULL OR end_date < ?::date)`, d, classID, d).Error; err != nil {
		return err
	}
	return r.conn(ctx).Exec(`UPDATE class_schedules SET effective_until = ?::date, updated_at = now()
		WHERE class_id = ? AND is_active AND deleted_at IS NULL AND effective_until IS NOT NULL AND effective_until < ?::date`,
		d, classID, d).Error
}

// SetClassDates đặt ngày bắt đầu/kết thúc của lớp theo lịch vừa xác nhận.
func (r *ScheduleRepository) SetClassDates(ctx context.Context, classID uuid.UUID, start, end time.Time) error {
	return r.conn(ctx).Exec(`UPDATE classes SET start_date = ?::date, end_date = ?::date, updated_at = now() WHERE id = ?`,
		start.Format("2006-01-02"), end.Format("2006-01-02"), classID).Error
}

// ClassAudience: giảng viên của lớp và học viên đang học (status active), cho thông báo đổi lịch.
func (r *ScheduleRepository) ClassAudience(ctx context.Context, classID uuid.UUID) (teachers, students []uuid.UUID, err error) {
	if err = r.conn(ctx).Raw(`SELECT teacher_id FROM teacher_classes WHERE class_id = ?`, classID).Scan(&teachers).Error; err != nil {
		return nil, nil, err
	}
	err = r.conn(ctx).Raw(`SELECT student_id FROM student_classes WHERE class_id = ? AND status = 'active'`, classID).Scan(&students).Error
	return teachers, students, err
}

// TeacherHasOverlappingSession: giảng viên có buổi chưa huỷ (của lớp chưa xoá, ở bất kỳ lớp nào họ dạy) cùng ngày, giao
// khoảng [start, end). Dùng khi đề xuất lịch cho lớp chưa tạo: người tạo lớp sẽ là giảng viên của lớp.
func (r *ScheduleRepository) TeacherHasOverlappingSession(ctx context.Context, teacherID uuid.UUID, date time.Time, start, end model.TimeOfDay) (bool, error) {
	var count int64
	err := r.conn(ctx).
		Table("class_sessions AS cs").
		Where("cs.deleted_at IS NULL AND EXISTS (SELECT 1 FROM classes c WHERE c.id = cs.class_id AND c.deleted_at IS NULL)").
		Where("cs.date = ?::date AND cs.status <> ?", date.Format("2006-01-02"), model.SessionCancelled).
		Where("cs.start_time < ?::time AND cs.end_time > ?::time", string(end), string(start)).
		Where("cs.class_id IN (SELECT tc.class_id FROM teacher_classes tc WHERE tc.teacher_id = ?)", teacherID).
		Count(&count).Error
	return count > 0, err
}

// SessionSubstitutes: giảng viên dạy thay của các buổi (bỏ trùng).
func (r *ScheduleRepository) SessionSubstitutes(ctx context.Context, sessionIDs []uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if len(sessionIDs) == 0 {
		return ids, nil
	}
	err := r.conn(ctx).Raw(`SELECT DISTINCT substitute_teacher_id FROM class_sessions WHERE id IN ? AND substitute_teacher_id IS NOT NULL`,
		sessionIDs).Scan(&ids).Error
	return ids, err
}

// ParentChild: một liên kết phụ huynh - học viên đang hiệu lực.
type ParentChild struct {
	ParentID uuid.UUID
	ChildID  uuid.UUID
}

// ActiveParentsOf: phụ huynh đã liên kết (status active) của các học viên.
func (r *ScheduleRepository) ActiveParentsOf(ctx context.Context, studentIDs []uuid.UUID) ([]ParentChild, error) {
	var rows []ParentChild
	if len(studentIDs) == 0 {
		return rows, nil
	}
	err := r.conn(ctx).Raw(`SELECT parent_user_id AS parent_id, student_user_id AS child_id FROM parent_student_relations
		WHERE student_user_id IN ? AND status = 'active'`, studentIDs).Scan(&rows).Error
	return rows, err
}

// MaterializedSchedules: lịch tuần sinh từ "Xác nhận lịch" (materialized) đang hoạt động của các lớp.
func (r *ScheduleRepository) MaterializedSchedules(ctx context.Context, classIDs []uuid.UUID) ([]model.ClassSchedule, error) {
	var out []model.ClassSchedule
	if len(classIDs) == 0 {
		return out, nil
	}
	err := r.conn(ctx).Where("class_id IN ? AND materialized AND is_active", classIDs).Find(&out).Error
	return out, err
}

// ActiveSessionDatesBySchedule: các cặp (schedule_id, ngày) có buổi chưa huỷ trong [from, to], của các lịch đã cho.
func (r *ScheduleRepository) ActiveSessionDatesBySchedule(ctx context.Context, scheduleIDs []uuid.UUID, from, to string) (map[uuid.UUID]map[string]bool, error) {
	out := map[uuid.UUID]map[string]bool{}
	if len(scheduleIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ScheduleID uuid.UUID
		Day        string
	}
	if err := r.conn(ctx).Raw(`SELECT schedule_id, to_char(date, 'YYYY-MM-DD') AS day FROM class_sessions
		WHERE schedule_id IN ? AND deleted_at IS NULL AND status <> ? AND date BETWEEN ?::date AND ?::date`,
		scheduleIDs, model.SessionCancelled, from, to).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		if out[row.ScheduleID] == nil {
			out[row.ScheduleID] = map[string]bool{}
		}
		out[row.ScheduleID][row.Day] = true
	}
	return out, nil
}
