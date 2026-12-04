package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// Mọi kiểm tra "trùng giờ" (HasOverlappingSession, HasOverlappingWeeklyOccurrence, FirstOverlap) dựng từ hai truy vấn gốc dưới đây,
// nên câu hỏi "có trùng không" và "trùng với cái gì" không thể lệch nhau.

// Phạm vi lớp/giảng viên: chính lớp `?` hoặc mọi lớp có chung giảng viên với nó (một giảng viên không dạy hai nơi cùng lúc).
const (
	sessionScopeSQL = `(cs.class_id = ? OR cs.class_id IN (
	SELECT tc2.class_id FROM teacher_classes tc2
	WHERE tc2.teacher_id IN (SELECT tc1.teacher_id FROM teacher_classes tc1 WHERE tc1.class_id = ?)))`
	weeklyScopeSQL = `(s.class_id = ? OR s.class_id IN (
	SELECT tc2.class_id FROM teacher_classes tc2
	WHERE tc2.teacher_id IN (SELECT tc1.teacher_id FROM teacher_classes tc1 WHERE tc1.class_id = ?)))`
)

// overlappingSessionsQuery: buổi (class_sessions AS cs) chưa huỷ cùng ngày, giao [start, end) trong phạm vi lớp/giảng viên của classID.
func (r *ScheduleRepository) overlappingSessionsQuery(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay) *gorm.DB {
	return r.conn(ctx).
		Table("class_sessions AS cs").
		// Table("... AS cs") bỏ qua bộ lọc xoá mềm tự động của GORM, nên phải lọc tay: buổi đã xoá mềm và buổi của
		// lớp đã xoá mềm không chiếm giờ (review R3 MINOR 3).
		Where("cs.deleted_at IS NULL AND EXISTS (SELECT 1 FROM classes c WHERE c.id = cs.class_id AND c.deleted_at IS NULL)").
		Where("cs.date = ?::date AND cs.status <> ?", date.Format("2006-01-02"), model.SessionCancelled).
		Where("cs.start_time < ?::time AND cs.end_time > ?::time", string(end), string(start)).
		Where(sessionScopeSQL, classID, classID)
}

// overlappingWeeklyQuery: lịch tuần (class_schedules AS s) còn hiệu lực có buổi rơi vào ngày này, chưa sinh thành buổi thật, giao [start, end).
func (r *ScheduleRepository) overlappingWeeklyQuery(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay) *gorm.DB {
	day := date.Format("2006-01-02")
	return r.conn(ctx).
		Table("class_schedules AS s").
		Where("s.deleted_at IS NULL AND s.is_active AND NOT s.materialized").
		// Chỉ lớp đang hoạt động và ngày nằm trong khoảng học của lớp: lịch của lớp nháp/lưu trữ/đã kết thúc không còn buổi ma.
		Where(`EXISTS (SELECT 1 FROM classes c WHERE c.id = s.class_id AND c.deleted_at IS NULL AND c.status = 'active'
			AND (c.start_date IS NULL OR c.start_date <= ?::date) AND (c.end_date IS NULL OR c.end_date >= ?::date))`, day, day).
		Where("s.day_of_week = ? AND s.effective_from <= ?::date AND (s.effective_until IS NULL OR s.effective_until >= ?::date)", int(date.Weekday()), day, day).
		Where("s.start_time < ?::time AND s.end_time > ?::time", string(end), string(start)).
		Where("NOT EXISTS (SELECT 1 FROM class_sessions cs WHERE cs.schedule_id = s.id AND cs.date = ?::date AND cs.deleted_at IS NULL)", day).
		Where(weeklyScopeSQL, classID, classID)
}

// OverlapEntry: mục đang chiếm giờ (buổi thật hoặc buổi "ma" của lịch tuần) và lớp của nó.
type OverlapEntry struct {
	ClassID   uuid.UUID
	ClassName string
	StartTime model.TimeOfDay
	EndTime   model.TimeOfDay
}

type overlapRow struct {
	ClassID   uuid.UUID
	ClassName string
	StartTime string
	EndTime   string
}

// FirstOverlap trả mục chiếm giờ mà HasOverlappingSession / HasOverlappingWeeklyOccurrence (cùng tham số) coi là trùng; nil nếu không
// có. Mục của chính lớp xếp trước mục của lớp cùng giảng viên; buổi thật xếp trước buổi "ma" của lịch tuần.
func (r *ScheduleRepository) FirstOverlap(ctx context.Context, classID uuid.UUID, date time.Time, start, end model.TimeOfDay) (*OverlapEntry, error) {
	var rows []overlapRow
	err := r.overlappingSessionsQuery(ctx, classID, date, start, end).
		Select("cs.class_id AS class_id, (SELECT c.name FROM classes c WHERE c.id = cs.class_id) AS class_name, to_char(cs.start_time, 'HH24:MI') AS start_time, to_char(cs.end_time, 'HH24:MI') AS end_time").
		Order(gorm.Expr("(cs.class_id = ?) DESC", classID)).Order("cs.start_time").Limit(1).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		err = r.overlappingWeeklyQuery(ctx, classID, date, start, end).
			Select("s.class_id AS class_id, (SELECT c.name FROM classes c WHERE c.id = s.class_id) AS class_name, to_char(s.start_time, 'HH24:MI') AS start_time, to_char(s.end_time, 'HH24:MI') AS end_time").
			Order(gorm.Expr("(s.class_id = ?) DESC", classID)).Order("s.start_time").Limit(1).Scan(&rows).Error
		if err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &OverlapEntry{ClassID: rows[0].ClassID, ClassName: rows[0].ClassName, StartTime: model.TimeOfDay(rows[0].StartTime), EndTime: model.TimeOfDay(rows[0].EndTime)}, nil
}
