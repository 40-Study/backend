package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// ORG-2.3 Ngưỡng cảnh báo mặc định của tổ chức (cấp "org") và tính lại cảnh báo toàn tổ chức. Cấp org áp cho mọi lớp của tổ
// chức, thấp hơn ngưỡng của giảng viên chính, lớp và học viên (xem thứ tự ở student_insight_thresholds.go).

// getOrgThresholds: đọc ngưỡng cấp org. Người có một quyền đọc học viên của tổ chức (orgInsightReadPerms) đọc được.
func (s *StudentInsightService) getOrgThresholds(ctx context.Context, actorID, orgID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.requireOrg(ctx, actorID, orgID, ErrOrgStudentForbidden, orgInsightReadPerms); err != nil {
		return nil, err
	}
	return s.orgThresholdsResponse(ctx, orgID)
}

func (s *StudentInsightService) orgThresholdsResponse(ctx context.Context, orgID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	row, err := s.orgThresholdRow(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := thresholdResponse(model.AlertThresholdScopeOrg, row, nil)
	out.OrganizationID = &orgID
	return out, nil
}

// putOrgThresholds ghi thay dòng cấp org. Cần ORG_STUDENT_ALERTS_MANAGE trong tổ chức.
func (s *StudentInsightService) putOrgThresholds(ctx context.Context, actorID, orgID uuid.UUID, v dto.AlertThresholdValuesDTO) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.requireOrg(ctx, actorID, orgID, errOrgAlertForbidden, orgAlertWritePerms); err != nil {
		return nil, err
	}
	if err := validateAlertThresholds(v); err != nil {
		return nil, err
	}
	row := &model.StudentAlertThreshold{Scope: model.AlertThresholdScopeOrg, OrganizationID: &orgID}
	if err := s.upsertThreshold(ctx, row, v, actorID, []string{"organization_id"}, "scope = 'org'"); err != nil {
		return nil, err
	}
	return s.orgThresholdsResponse(ctx, orgID)
}

// requireOrg: người gọi có một quyền trong perms ở tổ chức orgID (còn hoạt động) hoặc trả deny.
func (s *StudentInsightService) requireOrg(ctx context.Context, actorID, orgID uuid.UUID, deny error, perms []string) error {
	ok, err := orgAllows(ctx, s.classRepo, s.authz, actorID, &orgID, perms...)
	if err != nil {
		return err
	}
	if !ok {
		return deny
	}
	return nil
}

// RecomputeOrgAlerts: POST /organizations/:id/student-alerts/recompute không kèm class_id — tính lại cảnh báo mọi lớp active của tổ
// chức (sau khi đổi ngưỡng cấp org, khi không muốn chờ job 06:00). Mỗi tổ chức tối đa 1 lần/phút. Lớp khoá phí sàn (chỉ đọc) bị bỏ
// qua: tính lại là thao tác ghi. Trả tổng các bộ đếm của từng lớp.
func (s *StudentInsightService) RecomputeOrgAlerts(ctx context.Context, actorID, orgID uuid.UUID) (*dto.OrgAlertRecomputeDTO, error) {
	if err := s.requireOrg(ctx, actorID, orgID, errOrgAlertForbidden, orgAlertWritePerms); err != nil {
		return nil, err
	}
	if ok, err := s.tryWindowLock(ctx, "lock:student-alert-recompute-org:"+orgID.String(), time.Minute); err != nil {
		return nil, err
	} else if !ok {
		return nil, errInsightRecomputeRateLimited
	}
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Raw(`SELECT id FROM classes WHERE organization_id = ? AND status = 'active' AND deleted_at IS NULL ORDER BY id`, orgID).
		Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("load org classes: %w", err)
	}
	total := dto.OrgAlertRecomputeDTO{}
	now := s.now()
	for _, id := range ids {
		if locked := classPartnerLocked(ctx, id); locked {
			continue
		}
		c, err := s.evaluateClass(ctx, id, now)
		if err != nil {
			return nil, err
		}
		total.Classes++
		total.Opened, total.Updated, total.Closed = total.Opened+c.Opened, total.Updated+c.Updated, total.Closed+c.Closed
	}
	return &total, nil
}
