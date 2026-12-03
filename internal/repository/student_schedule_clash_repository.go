package repository

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ScheduleClash: một buổi/lịch của lớp định vào trùng giờ với lớp học viên đang học.
type ScheduleClash struct {
	ClassID   uuid.UUID `gorm:"column:class_id"`
	ClassName string    `gorm:"column:class_name"`
	// Date: ngày buổi trùng ("2006-01-02") khi trùng buổi cụ thể; rỗng khi trùng lịch lặp tuần.
	Date      string `gorm:"column:date"`
	DayOfWeek int    `gorm:"column:day_of_week"`
	StartTime string `gorm:"column:start_time"`
	EndTime   string `gorm:"column:end_time"`
}

// StudentScheduleClashRepository: lớp mới có trùng giờ với lớp học viên đang học không (phụ huynh chọn lớp cho con).
type StudentScheduleClashRepository struct {
	db       *gorm.DB
	schedule *ScheduleRepository
}

func NewStudentScheduleClashRepository(db *gorm.DB) *StudentScheduleClashRepository {
	return &StudentScheduleClashRepository{db: db, schedule: NewScheduleRepository(db)}
}

// weekly: hai lịch lặp tuần còn hiệu lực (chưa hết effective_until), cùng thứ, giờ chồng nhau, khoảng hiệu lực giao nhau.
const weeklyClashSQL = `
SELECT b.class_id, c.name AS class_name, '' AS date, a.day_of_week,
       to_char(b.start_time, 'HH24:MI') AS start_time, to_char(b.end_time, 'HH24:MI') AS end_time
FROM class_schedules a
JOIN class_schedules b ON b.day_of_week = a.day_of_week
  AND a.start_time < b.end_time AND b.start_time < a.end_time
  AND a.effective_from <= COALESCE(b.effective_until, 'infinity'::date)
  AND b.effective_from <= COALESCE(a.effective_until, 'infinity'::date)
JOIN classes c ON c.id = b.class_id AND c.deleted_at IS NULL
WHERE a.class_id = ? AND b.class_id IN ? AND b.class_id <> a.class_id
  AND a.deleted_at IS NULL AND b.deleted_at IS NULL AND a.is_active AND b.is_active
  AND COALESCE(a.effective_until, 'infinity'::date) >= CURRENT_DATE
  AND COALESCE(b.effective_until, 'infinity'::date) >= CURRENT_DATE
ORDER BY a.day_of_week, b.start_time
LIMIT 1`

// sessions: buổi cụ thể từ hôm nay trở đi (cả buổi ngoài lịch lặp), chưa huỷ/chưa xong, cùng ngày và chồng giờ.
const sessionClashSQL = `
SELECT b.class_id, c.name AS class_name, to_char(a.date, 'YYYY-MM-DD') AS date, EXTRACT(DOW FROM a.date)::int AS day_of_week,
       to_char(b.start_time, 'HH24:MI') AS start_time, to_char(b.end_time, 'HH24:MI') AS end_time
FROM class_sessions a
JOIN class_sessions b ON b.date = a.date AND a.start_time < b.end_time AND b.start_time < a.end_time
JOIN classes c ON c.id = b.class_id AND c.deleted_at IS NULL
WHERE a.class_id = ? AND b.class_id IN ? AND b.class_id <> a.class_id
  AND a.deleted_at IS NULL AND b.deleted_at IS NULL
  AND a.date >= CURRENT_DATE
  AND a.status NOT IN ('cancelled', 'completed') AND b.status NOT IN ('cancelled', 'completed')
ORDER BY a.date, b.start_time
LIMIT 1`

// FindClash trả lần trùng đầu tiên giữa lớp classID và các lớp học viên đang học (GetStudentClassIDs: còn là thành viên,
// lớp chưa xoá, khoá theo lớp còn ghi danh) cộng `also` (lớp đã chọn trong đơn mở khác / cùng đơn), hoặc nil khi không
// trùng. Xét cả lịch lặp tuần lẫn buổi cụ thể. `db`: transaction tạo đơn (nil = kết nối thường).
func (r *StudentScheduleClashRepository) FindClash(ctx context.Context, db *gorm.DB, studentID, classID uuid.UUID, also []uuid.UUID) (*ScheduleClash, error) {
	if db == nil {
		db = r.db
	}
	mine, err := r.schedule.GetStudentClassIDs(ctx, studentID)
	if err != nil {
		return nil, fmt.Errorf("student classes: %w", err)
	}
	mine = append(mine, also...)
	if len(mine) == 0 {
		return nil, nil
	}
	for _, q := range []string{weeklyClashSQL, sessionClashSQL} {
		var rows []ScheduleClash
		if err := db.WithContext(ctx).Raw(q, classID, mine).Scan(&rows).Error; err != nil {
			return nil, fmt.Errorf("schedule clash: %w", err)
		}
		if len(rows) > 0 {
			return &rows[0], nil
		}
	}
	return nil, nil
}
