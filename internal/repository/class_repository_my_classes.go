package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// ClassAccessFacts: mọi dữ kiện về quan hệ của MỘT người với một lớp mà cờ quyền của danh sách lớp cần, đọc một lần cho
// cả danh sách (không N+1). Cùng nguồn với các hàm kiểm từng lớp: TeacherRole ~ TeacherClassExists/GetTeacherRole,
// CourseInstructor ~ courseInstructorOf (khoá chưa xoá), OrgLive ~ OrganizationActive (tổ chức chưa xoá, đang hoạt động).
type ClassAccessFacts struct {
	ClassID          uuid.UUID
	TeacherRole      *string // nil = không thuộc teacher_classes của lớp
	CourseName       *string // tên khoá chưa xoá của lớp
	CourseInstructor bool
	OrgLive          bool
}

// ClassAccessFactsForUser trả dữ kiện quyền của userID trên từng lớp trong classIDs (lớp đã xoá mềm không có khoá).
func (r *ClassRepository) ClassAccessFactsForUser(ctx context.Context, userID uuid.UUID, classIDs []uuid.UUID) (map[uuid.UUID]ClassAccessFacts, error) {
	out := make(map[uuid.UUID]ClassAccessFacts, len(classIDs))
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []ClassAccessFacts
	err := r.db.WithContext(ctx).Raw(`
SELECT c.id AS class_id,
       tc.role AS teacher_role,
       COALESCE(co.instructor_id = ?, false) AS course_instructor,
       co.title AS course_name,
       (o.id IS NOT NULL) AS org_live
FROM classes c
LEFT JOIN teacher_classes tc ON tc.class_id = c.id AND tc.teacher_id = ?
LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL
LEFT JOIN organizations o ON o.id = c.organization_id AND o.deleted_at IS NULL AND o.status = 'active'
WHERE c.id IN ? AND c.deleted_at IS NULL`, userID, userID, classIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ClassID] = row
	}
	return out, nil
}

// ListSubstituteOnlySessionsSince: các buổi CHƯA HUỶ, ngày >= from, của lớp chưa xoá mà userID dạy thay và userID KHÔNG
// thuộc teacher_classes của lớp đó (lớp đã có trong /classes/me thì không cần thêm). Người gọi lọc tiếp theo giờ chính xác.
func (r *ClassRepository) ListSubstituteOnlySessionsSince(ctx context.Context, userID uuid.UUID, from time.Time) ([]model.ClassSession, error) {
	var sessions []model.ClassSession
	err := r.db.WithContext(ctx).
		Where("substitute_teacher_id = ? AND status <> ?", userID, model.SessionCancelled).
		Where("date >= ?::date", from.Format(dateLayout)).
		Where("EXISTS (SELECT 1 FROM classes c WHERE c.id = class_sessions.class_id AND c.deleted_at IS NULL)").
		Where("NOT EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = class_sessions.class_id AND tc.teacher_id = ?)", userID).
		Find(&sessions).Error
	return sessions, err
}

// GetByIDs: các lớp chưa xoá trong ids, mới tạo trước.
func (r *ClassRepository) GetByIDs(ctx context.Context, ids []uuid.UUID) ([]model.Class, error) {
	var classes []model.Class
	if len(ids) == 0 {
		return classes, nil
	}
	err := r.db.WithContext(ctx).Where("id IN ?", ids).Order("created_at DESC").Find(&classes).Error
	return classes, err
}
