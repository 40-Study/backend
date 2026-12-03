package repository

import (
	"context"

	"github.com/google/uuid"
)

// AssignmentClassCounts: số liệu nộp/chấm của một bài tập trong lớp, cho danh sách bài tập của lớp.
//   - StudentCount: học viên ĐANG học lớp (StudentClassActiveCondition), cùng một số cho mọi bài của lớp.
//   - SubmittedCount: học viên đang học đã có ít nhất một bài nộp (chưa xoá) cho bài tập.
//   - NeedsGradingCount: trong số đó, người chưa có điểm của bài tập trong sổ điểm lớp (grades chưa xoá, cùng
//     assignment_id + student_id + class_id). Đúng định nghĩa "Chưa chấm" của màn chấm bài: mỗi học viên một dòng (bài
//     nộp mới nhất), đã chấm khi và chỉ khi có bản ghi điểm, không suy từ verdict của máy chấm.
type AssignmentClassCounts struct {
	AssignmentID      uuid.UUID
	StudentCount      int64
	SubmittedCount    int64
	NeedsGradingCount int64
}

// ClassAssignmentCounts trả số liệu của các bài assignmentIDs trong lớp classID bằng MỘT truy vấn gộp (không N+1).
func (r *AssignmentRepository) ClassAssignmentCounts(ctx context.Context, classID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]AssignmentClassCounts, error) {
	out := make(map[uuid.UUID]AssignmentClassCounts, len(assignmentIDs))
	if len(assignmentIDs) == 0 {
		return out, nil
	}
	var rows []AssignmentClassCounts
	err := r.db.WithContext(ctx).Raw(`
WITH members AS (
  SELECT student_id FROM student_classes WHERE class_id = ? AND `+StudentClassActiveCondition+`
)
SELECT a.id AS assignment_id,
       (SELECT count(*) FROM members) AS student_count,
       count(DISTINCT s.user_id) AS submitted_count,
       count(DISTINCT s.user_id) FILTER (WHERE NOT EXISTS (
         SELECT 1 FROM grades g
         WHERE g.assignment_id = a.id AND g.student_id = s.user_id AND g.class_id = ? AND g.deleted_at IS NULL
       )) AS needs_grading_count
FROM assignments a
LEFT JOIN submissions s ON s.assignment_id = a.id AND s.deleted_at IS NULL
  AND s.user_id IN (SELECT student_id FROM members)
WHERE a.id IN ?
GROUP BY a.id`, classID, classID, assignmentIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.AssignmentID] = row
	}
	return out, nil
}
