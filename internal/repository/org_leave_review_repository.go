package repository

import (
	"context"

	"github.com/google/uuid"
)

// OrgReviewClassIDs: các lớp CỦA TỔ CHỨC orgID có đơn xin nghỉ (theo status) mà người duyệt không phải người xin. classID != nil
// thu hẹp về đúng lớp đó (lớp không thuộc tổ chức thì không ra dòng nào). Quyền của người gọi trong tổ chức do service kiểm; hàm
// này chỉ giới hạn phạm vi theo tổ chức, KHÔNG xét vai riêng trên lớp (người duyệt ở đây duyệt theo quyền tổ chức).
func (r *TeacherLeaveRequestRepository) OrgReviewClassIDs(ctx context.Context, reviewerID, orgID uuid.UUID, classID *uuid.UUID, status string) ([]uuid.UUID, error) {
	q := r.leaveReviewBase(ctx, reviewerID, status).Where("c.organization_id = ?", orgID)
	if classID != nil {
		q = q.Where("c.id = ?", *classID)
	}
	var ids []uuid.UUID
	err := q.Distinct().Pluck("cs.class_id", &ids).Error
	return ids, err
}
