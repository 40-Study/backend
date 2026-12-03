package repository

import (
	"context"

	"github.com/google/uuid"
)

// ClassOwners: như ClassOwner nhưng cho nhiều lớp trong MỘT truy vấn (danh sách lớp không N+1). Cùng luật: lớp thuộc tổ
// chức -> tổ chức; lớp cá nhân -> giảng viên chính, không có thì người tạo lớp.
func (r *PlatformFeeRepository) ClassOwners(ctx context.Context, classIDs []uuid.UUID) (map[uuid.UUID]ClassOwner, error) {
	out := make(map[uuid.UUID]ClassOwner, len(classIDs))
	if len(classIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ClassID        uuid.UUID
		OrganizationID *uuid.UUID
		TeacherID      *uuid.UUID
	}
	err := r.db.WithContext(ctx).Raw(`
		SELECT c.id AS class_id, c.organization_id,
		       COALESCE((SELECT tc.teacher_id FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.role = 'primary' LIMIT 1), c.created_by) AS teacher_id
		FROM classes c WHERE c.id IN ?`, classIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ClassID] = ClassOwner{OrganizationID: row.OrganizationID, TeacherID: row.TeacherID}
	}
	return out, nil
}
