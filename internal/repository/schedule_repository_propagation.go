package repository

// schedule_repository_propagation.go: truy vấn cho việc lan truyền thay đổi của lịch tuần sang các buổi đã sinh từ nó.
// Mọi hàm dùng r.conn(ctx) nên chạy trong transaction của RunInClassSessionLock khi được gọi từ đó.

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// SessionsOfScheduleForUpdate: mọi buổi chưa xoá sinh từ lịch tuần (mọi trạng thái), theo ngày tăng dần, khoá dòng
// (SELECT ... FOR UPDATE) để không ai sửa/điểm danh chen vào giữa lúc dời.
func (r *ScheduleRepository) SessionsOfScheduleForUpdate(ctx context.Context, scheduleID uuid.UUID) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.conn(ctx).Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("schedule_id = ?", scheduleID).
		Order("date ASC, start_time ASC, session_number ASC").
		Find(&sessions).Error
	return sessions, err
}

// SessionIDsWithAttendance: trong ids, các buổi đã có ít nhất một dòng điểm danh.
func (r *ScheduleRepository) SessionIDsWithAttendance(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	return r.sessionIDsReferencedBy(ctx, "session_attendances", ids)
}

// SessionIDsWithLeaveOrAbsenceRequests: trong ids, các buổi đã có đơn xin nghỉ của học viên hoặc đơn nghỉ dạy của giảng viên
// (xoá buổi sẽ làm các đơn đó mồ côi).
func (r *ScheduleRepository) SessionIDsWithLeaveOrAbsenceRequests(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out, err := r.sessionIDsReferencedBy(ctx, "absence_requests", ids)
	if err != nil {
		return nil, err
	}
	leave, err := r.sessionIDsReferencedBy(ctx, "teacher_leave_requests", ids)
	if err != nil {
		return nil, err
	}
	for id := range leave {
		out[id] = true
	}
	return out, nil
}

// sessionIDsReferencedBy: ids có ít nhất một dòng trong bảng table (cột session_id). table là hằng của repository, không phải input.
func (r *ScheduleRepository) sessionIDsReferencedBy(ctx context.Context, table string, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := make(map[uuid.UUID]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var found []uuid.UUID
	if err := r.conn(ctx).Raw("SELECT DISTINCT session_id FROM "+table+" WHERE session_id IN ?", ids).Scan(&found).Error; err != nil {
		return nil, err
	}
	for _, id := range found {
		out[id] = true
	}
	return out, nil
}

// DeleteSessionsByIDs xoá mềm các buổi.
func (r *ScheduleRepository) DeleteSessionsByIDs(ctx context.Context, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	return r.conn(ctx).Where("id IN ?", ids).Delete(&model.ClassSession{}).Error
}
