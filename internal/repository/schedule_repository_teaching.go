package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// SessionAttendanceProgress: học viên đang học lớp của buổi và số người trong họ đã có dòng điểm danh.
type SessionAttendanceProgress struct {
	SessionID       uuid.UUID
	StudentCount    int
	AttendanceCount int
}

func (r *ScheduleRepository) GetTeacherClassRoles(ctx context.Context, teacherID uuid.UUID) (map[uuid.UUID]string, error) {
	var rows []struct {
		ClassID uuid.UUID
		Role    string
	}
	if err := r.db.WithContext(ctx).Table("teacher_classes").Select("class_id, role").
		Where("teacher_id = ?", teacherID).Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		out[row.ClassID] = row.Role
	}
	return out, nil
}

func (r *ScheduleRepository) GetTeacherClassRole(ctx context.Context, classID, teacherID uuid.UUID) (string, error) {
	var roles []string
	err := r.db.WithContext(ctx).Table("teacher_classes").
		Where("class_id = ? AND teacher_id = ?", classID, teacherID).Limit(1).Pluck("role", &roles).Error
	if err != nil || len(roles) == 0 {
		return "", err
	}
	return roles[0], nil
}

func (r *ScheduleRepository) GetSubstituteSessionsByDateRange(ctx context.Context, teacherID uuid.UUID, startDate, endDate string) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Preload("Class").
		Where("substitute_teacher_id = ? AND date >= ? AND date <= ? AND status <> ?", teacherID, startDate, endDate, model.SessionCancelled).
		Order("date ASC, start_time ASC").
		Find(&sessions).Error
	return sessions, err
}

func (r *ScheduleRepository) GetSessionAttendanceProgress(ctx context.Context, sessionIDs []uuid.UUID) (map[uuid.UUID]SessionAttendanceProgress, error) {
	out := make(map[uuid.UUID]SessionAttendanceProgress, len(sessionIDs))
	if len(sessionIDs) == 0 {
		return out, nil
	}
	var rows []SessionAttendanceProgress
	// Chỉ đếm dòng điểm danh của học viên ĐANG học lớp: học viên đã rời lớp vẫn còn dòng cũ nhưng không làm "đủ" giả.
	err := r.db.WithContext(ctx).Raw(`
SELECT cs.id AS session_id,
  (SELECT count(*) FROM student_classes sc WHERE sc.class_id = cs.class_id AND `+qualifiedStudentClassActive("sc")+`) AS student_count,
  (SELECT count(*) FROM session_attendances sa
     JOIN student_classes sc ON sc.student_id = sa.student_id AND sc.class_id = cs.class_id AND `+qualifiedStudentClassActive("sc")+`
     WHERE sa.session_id = cs.id) AS attendance_count
FROM class_sessions cs WHERE cs.id IN ?`, sessionIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.SessionID] = row
	}
	return out, nil
}

// qualifiedStudentClassActive: StudentClassActiveCondition cho bảng student_classes có bí danh alias (một định nghĩa "đang học").
func qualifiedStudentClassActive(alias string) string {
	return fmt.Sprintf("(%[1]s.status = 'active' OR %[1]s.status = '' OR %[1]s.status IS NULL)", alias)
}

func (r *ScheduleRepository) FindSessionByScheduleAndDate(ctx context.Context, scheduleID uuid.UUID, date time.Time) (*model.ClassSession, error) {
	return findSessionByScheduleAndDate(r.db.WithContext(ctx), scheduleID, date)
}

func findSessionByScheduleAndDate(db *gorm.DB, scheduleID uuid.UUID, date time.Time) (*model.ClassSession, error) {
	var session model.ClassSession
	err := db.Where("schedule_id = ? AND date = ?::date", scheduleID, date.Format("2006-01-02")).
		Order("created_at ASC").First(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func (r *ScheduleRepository) CreateScheduleOccurrence(ctx context.Context, session *model.ClassSession, beforeCreate func() error) (*model.ClassSession, bool, error) {
	if session.ScheduleID == nil {
		return nil, false, errors.New("schedule occurrence needs a schedule_id")
	}
	var existing *model.ClassSession
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Khoá theo LỚP tới hết transaction: kiểm-rồi-tạo cùng một (lịch, ngày) không bị hai request đồng thời cùng lọt qua, và
		// hai ngày khác nhau của cùng lớp không cùng đọc một MAX(session_number). Chỉ các lần tạo từ lịch lặp xếp hàng với nhau.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "class-session-number|"+session.ClassID.String()).Error; err != nil {
			return err
		}
		found, err := findSessionByScheduleAndDate(tx, *session.ScheduleID, session.Date)
		if err != nil {
			return err
		}
		if found == nil {
			found, err = adoptUnlinkedSession(tx, session)
			if err != nil {
				return err
			}
		}
		if found != nil {
			existing = found
			return nil
		}
		if beforeCreate != nil {
			if err := beforeCreate(); err != nil {
				return err
			}
		}
		var maxNum int
		if err := tx.Model(&model.ClassSession{}).Where("class_id = ?", session.ClassID).
			Select("COALESCE(MAX(session_number), 0)").Scan(&maxNum).Error; err != nil {
			return err
		}
		session.SessionNumber = maxNum + 1
		if err := tx.Create(session).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if created {
		return session, true, nil
	}
	return existing, false, nil
}

// adoptUnlinkedSession gắn vào lịch của session một buổi lẻ chưa thuộc lịch nào, cùng lớp, cùng ngày, đúng khung giờ, chưa
// huỷ (buổi tạo tay ở giờ gốc trước đó), để lần dự kiến đó không hiện thêm một buổi nữa. nil khi không có buổi như vậy.
func adoptUnlinkedSession(tx *gorm.DB, session *model.ClassSession) (*model.ClassSession, error) {
	var found model.ClassSession
	err := tx.Where("class_id = ? AND date = ?::date AND start_time = ?::time AND end_time = ?::time AND schedule_id IS NULL AND status <> ?",
		session.ClassID, session.Date.Format("2006-01-02"), string(session.StartTime), string(session.EndTime), model.SessionCancelled).
		Order("created_at ASC").First(&found).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Model(&model.ClassSession{}).Where("id = ?", found.ID).Update("schedule_id", session.ScheduleID).Error; err != nil {
		return nil, err
	}
	found.ScheduleID = session.ScheduleID
	return &found, nil
}
