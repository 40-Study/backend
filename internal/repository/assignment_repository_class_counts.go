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
//     nộp mới nhất), đã chấm khi và chỉ khi có bản ghi điểm, không suy từ verdict của máy chấm. Khác biệt có chủ ý: chỉ
//     tính học viên đang học, còn màn chấm bài liệt kê mọi người đã nộp (kể cả người đã nghỉ lớp).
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
),
submitters AS (
  -- Một dòng mỗi (bài, học viên) trước khi tra điểm: nộp lại nhiều lần không nhân số lần tra bảng grades.
  SELECT DISTINCT s.assignment_id, s.user_id FROM submissions s
  WHERE s.assignment_id IN ? AND s.deleted_at IS NULL AND s.user_id IN (SELECT student_id FROM members)
)
SELECT a.id AS assignment_id,
       (SELECT count(*) FROM members) AS student_count,
       count(sub.user_id) AS submitted_count,
       count(sub.user_id) FILTER (WHERE NOT EXISTS (
         SELECT 1 FROM grades g
         WHERE g.assignment_id = a.id AND g.student_id = sub.user_id AND g.class_id = ? AND g.deleted_at IS NULL
       )) AS needs_grading_count
FROM assignments a
LEFT JOIN submitters sub ON sub.assignment_id = a.id
WHERE a.id IN ?
GROUP BY a.id`, classID, assignmentIDs, classID, assignmentIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.AssignmentID] = row
	}
	return out, nil
}
