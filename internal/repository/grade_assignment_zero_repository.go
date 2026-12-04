package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// AssignmentZeroState: đọc trong transaction sổ điểm (kiểm lại trước khi cho 0 điểm): học viên nào đã có bài nộp, và hạn
// riêng đã duyệt muộn nhất của từng học viên.
func (r *GradeRepository) AssignmentZeroState(ctx context.Context, assignmentID uuid.UUID, studentIDs []uuid.UUID) (map[uuid.UUID]bool, map[uuid.UUID]time.Time, error) {
	submitted, until := map[uuid.UUID]bool{}, map[uuid.UUID]time.Time{}
	if len(studentIDs) == 0 {
		return submitted, until, nil
	}
	var subs []uuid.UUID
	if err := r.db.WithContext(ctx).Raw(`SELECT DISTINCT user_id FROM submissions
WHERE assignment_id = ? AND user_id IN ? AND deleted_at IS NULL`, assignmentID, studentIDs).Scan(&subs).Error; err != nil {
		return nil, nil, err
	}
	for _, id := range subs {
		submitted[id] = true
	}
	var exts []struct {
		StudentID uuid.UUID
		Until     time.Time
	}
	if err := r.db.WithContext(ctx).Raw(`SELECT student_id, max(approved_until) AS until FROM extension_requests
WHERE assignment_id = ? AND student_id IN ? AND deleted_at IS NULL AND status = 'approved' AND approved_until IS NOT NULL
GROUP BY student_id`, assignmentID, studentIDs).Scan(&exts).Error; err != nil {
		return nil, nil, err
	}
	for _, e := range exts {
		until[e.StudentID] = e.Until
	}
	return submitted, until, nil
}
