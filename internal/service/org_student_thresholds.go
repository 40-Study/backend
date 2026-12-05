package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// ORG-2.3 Ngưỡng cảnh báo mặc định của tổ chức (cấp "org") và tính lại cảnh báo toàn tổ chức. Cấp org áp cho mọi lớp của tổ
// chức, CAO hơn ngưỡng mặc định riêng của giảng viên chính, thấp hơn ghi đè cấp lớp và học viên (xem student_insight_thresholds.go).
// Bỏ ngưỡng cấp org: PUT với mọi trường null (về kế thừa giảng viên chính / mặc định hệ thống).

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

// OrgAlertRecomputeEnqueuer: xếp task tính lại cảnh báo toàn tổ chức (Asynq, duy nhất theo tổ chức). Trả
// ErrOrgAlertRecomputeQueued khi tổ chức đã có task đang chờ / đang chạy (vẫn coi là đã xếp).
type OrgAlertRecomputeEnqueuer func(ctx context.Context, orgID uuid.UUID) error

// ErrOrgAlertRecomputeQueued: tổ chức đã có task tính lại đang chờ / đang chạy.
var ErrOrgAlertRecomputeQueued = errors.New("org alert recompute already queued")

// StudentAlertOrgRecomputeTimeout: asynq.Timeout của task tính lại toàn tổ chức (cũng là TTL khoá duy nhất theo tổ chức).
const StudentAlertOrgRecomputeTimeout = 15 * time.Minute

// SetOrgAlertRecomputeEnqueuer gắn hàng đợi cho RecomputeOrgAlerts; không gắn (môi trường không có Asynq) thì chạy đồng bộ.
func (s *StudentInsightService) SetOrgAlertRecomputeEnqueuer(fn OrgAlertRecomputeEnqueuer) {
	s.enqueueOrgRecompute = fn
}

// RecomputeOrgAlerts: POST /organizations/:id/student-alerts/recompute không kèm class_id — tính lại cảnh báo mọi lớp active của tổ
// chức (sau khi đổi ngưỡng cấp org, khi không muốn chờ job 06:00). Mỗi tổ chức tối đa 1 lần/phút. Có hàng đợi: xếp một task Asynq
// (duy nhất theo tổ chức) và trả {queued: true} ngay (HTTP 202); worker chạy RunOrgAlertRecompute. Không có hàng đợi, hoặc xếp
// lỗi (Redis hỏng): chạy đồng bộ theo lô và trả bộ đếm (queued = false).
func (s *StudentInsightService) RecomputeOrgAlerts(ctx context.Context, actorID, orgID uuid.UUID) (*dto.OrgAlertRecomputeDTO, error) {
	if err := s.requireOrg(ctx, actorID, orgID, errOrgAlertForbidden, orgAlertWritePerms); err != nil {
		return nil, err
	}
	if ok, err := s.tryWindowLock(ctx, "lock:student-alert-recompute-org:"+orgID.String(), time.Minute); err != nil {
		return nil, err
	} else if !ok {
		return nil, errInsightRecomputeRateLimited
	}
	if s.enqueueOrgRecompute != nil {
		err := s.enqueueOrgRecompute(ctx, orgID)
		if err == nil || errors.Is(err, ErrOrgAlertRecomputeQueued) {
			return &dto.OrgAlertRecomputeDTO{Queued: true}, nil
		}
		log.Printf("[STUDENT-ALERT] xếp task tính lại tổ chức %s lỗi, chạy đồng bộ: %v", orgID, err)
	}
	res, err := s.RunOrgAlertRecompute(ctx, orgID)
	if err != nil {
		return nil, err
	}
	return &dto.OrgAlertRecomputeDTO{Classes: res.Classes, Opened: res.Opened, Updated: res.Updated, Closed: res.Closed, Errors: res.Errors}, nil
}

// RunOrgAlertRecompute: tính lại cảnh báo mọi lớp active của tổ chức (worker Asynq, hoặc đồng bộ khi không có hàng đợi). Duyệt
// lớp theo trang khoá (id) studentAlertClassBatch lớp một trang; mỗi trang tra khoá phí sàn một lượt (lớp khoá - chỉ đọc - bỏ
// qua) qua evaluateClasses; lớp lỗi được đếm (Errors) rồi đi tiếp, không bỏ dở cả tổ chức. Tổ chức không còn hoạt động: không làm gì.
func (s *StudentInsightService) RunOrgAlertRecompute(ctx context.Context, orgID uuid.UUID) (StudentAlertSweepResult, error) {
	var res StudentAlertSweepResult
	if live, err := s.classRepo.OrganizationActive(ctx, orgID); err != nil {
		return res, fmt.Errorf("verify organization: %w", err)
	} else if !live {
		res.Skipped = true
		return res, nil
	}
	now := s.now()
	var after uuid.UUID
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		var ids []uuid.UUID
		if err := s.db.WithContext(ctx).Raw(`SELECT id FROM classes WHERE organization_id = ? AND status = 'active' AND deleted_at IS NULL
  AND id > ? ORDER BY id LIMIT ?`, orgID, after, studentAlertClassBatch).Scan(&ids).Error; err != nil {
			return res, fmt.Errorf("load org classes: %w", err)
		}
		s.evaluateClasses(ctx, ids, now, &res)
		if len(ids) < studentAlertClassBatch {
			break
		}
		after = ids[len(ids)-1]
	}
	if res.Errors > 0 {
		log.Printf("[STUDENT-ALERT] tính lại tổ chức %s: %d lớp lỗi", orgID, res.Errors)
	}
	return res, ctx.Err()
}
