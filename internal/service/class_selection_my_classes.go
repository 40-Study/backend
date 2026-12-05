package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// MyClasses: GET /me/classes. Mọi lớp userID đang học, kể cả lớp không gắn khoá. Trang "Lớp của tôi" của học viên dựng từ đây
// thay vì suy lớp từ các khoá đã ghi danh (lớp không có khoá thì không bao giờ hiện, hai lớp cùng khoá chỉ hiện một).
func (s *ClassSelectionService) MyClasses(ctx context.Context, userID uuid.UUID) ([]dto.StudentMyClassDTO, error) {
	rows, err := s.repo.MemberClasses(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.StudentMyClassDTO, 0, len(rows))
	for i := range rows {
		c := &rows[i].Class
		out = append(out, dto.StudentMyClassDTO{
			ClassID: c.ID, ClassName: c.Name, Status: c.Status, IsEnded: isClassEnded(c, s.now()),
			PartnerLocked: c.OrganizationID != nil && classPartnerLocked(ctx, c.ID),
			CourseID:      c.CourseID, CourseTitle: rows[i].CourseTitle,
		})
	}
	return out, nil
}
