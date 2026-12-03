package service

import (
	"context"
	"log"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// classLockBatcher: cổng phí sàn trả lời "lớp có bị khoá không" cho nhiều lớp một lượt. PlatformFeeLock có; cổng khác
// (test) không có thì classesPartnerLocked rơi về ClassLocked từng lớp, cùng kết quả.
type classLockBatcher interface {
	ClassesLocked(ctx context.Context, classIDs []uuid.UUID) map[uuid.UUID]bool
}

// classesPartnerLocked: classPartnerLocked cho cả danh sách lớp. Lớp không có trong kết quả = không khoá.
func classesPartnerLocked(ctx context.Context, classIDs []uuid.UUID) map[uuid.UUID]bool {
	g := activePartnerGate(ctx)
	if g == nil || len(classIDs) == 0 {
		return map[uuid.UUID]bool{}
	}
	if b, ok := g.(classLockBatcher); ok {
		return b.ClassesLocked(ctx, classIDs)
	}
	out := make(map[uuid.UUID]bool, len(classIDs))
	for _, id := range classIDs {
		out[id] = g.ClassLocked(ctx, id)
	}
	return out
}

// ClassesLocked: ClassLocked cho nhiều lớp. Chủ lớp đọc một truy vấn; khoá của từng chủ (tổ chức / giảng viên) đi qua
// OwnerLocked (có nhớ), nên số truy vấn theo số CHỦ khác nhau, không theo số lớp. Lỗi DB thì cho qua như ClassLocked.
func (l *PlatformFeeLock) ClassesLocked(ctx context.Context, classIDs []uuid.UUID) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(classIDs))
	if l == nil || len(classIDs) == 0 {
		return out
	}
	owners, err := l.repo.ClassOwners(ctx, classIDs)
	if err != nil {
		log.Printf("[PLATFORM-FEE] tra chủ %d lớp lỗi (cho qua): %v", len(classIDs), err)
		return out
	}
	for id, owner := range owners {
		if owner.OrganizationID != nil {
			out[id], _ = l.OwnerLocked(ctx, model.PlatformFeeTargetOrg, *owner.OrganizationID)
			continue
		}
		out[id] = l.teacherLocked(ctx, owner.TeacherID)
	}
	return out
}
