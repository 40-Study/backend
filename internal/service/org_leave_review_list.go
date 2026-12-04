package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// ListForOrg: đơn xin nghỉ của giảng viên thuộc các lớp CỦA TỔ CHỨC orgID, cho trang /org/leave-requests. Khác List (mọi lớp
// người gọi duyệt được, kể cả lớp cá nhân và tổ chức khác): ở đây tổ chức lấy từ URL, nên người quản lý nhiều tổ chức hay vừa là
// giảng viên vừa là chủ tổ chức không bị lẫn đơn. Người gọi phải có ORG_LEAVE_APPROVE trong ĐÚNG tổ chức (admin hệ thống thì
// không cần); đơn của chính người gọi bị loại; lớp khoá phí sàn bị ẩn như ở List (duyệt sẽ bị từ chối). Duyệt/từ chối vẫn đi
// qua POST /leave-requests/:requestId/approve|reject (cùng leaveDecider).
func (s *TeacherLeaveReviewService) ListForOrg(ctx context.Context, actorID uuid.UUID, isAdmin bool, orgID uuid.UUID, classID *uuid.UUID, status string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error) {
	if status != "" && !containsString(model.TeacherLeaveStatuses, status) {
		return nil, apperr.BadRequestCode(ErrTeacherLeaveInvalidStatus, "Trạng thái lọc không hợp lệ. Dùng một trong: "+strings.Join(model.TeacherLeaveStatuses, ", ")+".")
	}
	if !isAdmin {
		managed, err := managedOrgIDsOf(ctx, s.classRepo, s.authz, actorID, &orgID, orgLeaveApprovePerms...)
		if err != nil {
			return nil, fmt.Errorf("load managed organizations: %w", err)
		}
		if len(managed) == 0 {
			return nil, errLeaveForbidden
		}
	}
	page, pageSize = absencePaging(page, pageSize)
	candidates, err := s.repo.OrgReviewClassIDs(ctx, actorID, orgID, classID, status)
	if err != nil {
		return nil, fmt.Errorf("load organization classes with leave requests: %w", err)
	}
	locked := classesPartnerLocked(ctx, candidates)
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, id := range candidates {
		if isAdmin || !locked[id] {
			ids = append(ids, id)
		}
	}
	rows, total, err := s.repo.ListForReview(ctx, repository.TeacherLeaveReviewFilter{ReviewerID: actorID, ClassIDs: ids, Status: status}, page, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list organization leave requests: %w", err)
	}
	items := make([]dto.TeacherLeaveRequestDTO, len(rows))
	for i := range rows {
		items[i] = toTeacherLeaveRequestDTO(&rows[i])
	}
	return &dto.TeacherLeaveRequestListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}
