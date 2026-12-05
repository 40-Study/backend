package asynq_queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// TaskStudentAlertRecomputeOrg (ORG-2.3): tính lại cảnh báo học viên mọi lớp active của MỘT tổ chức, xếp từ
// POST /organizations/:organization_id/student-alerts/recompute (không kèm class_id). Duy nhất theo tổ chức (payload chỉ có id).
const TaskStudentAlertRecomputeOrg string = "student_alert_recompute_org"

// studentAlertRecomputeOrgQueue: hàng đợi ưu tiên thấp, cùng hai job quét cảnh báo định kỳ.
const studentAlertRecomputeOrgQueue = "low"

// StudentAlertRecomputeOrgPayload: payload của task (chỉ id tổ chức, để khoá duy nhất theo tổ chức).
type StudentAlertRecomputeOrgPayload struct {
	OrganizationID uuid.UUID `json:"organization_id"`
}

// HandleStudentAlertRecomputeOrg: handler của task; run là StudentInsightService.RunOrgAlertRecompute (bỏ bộ đếm).
func HandleStudentAlertRecomputeOrg(run func(ctx context.Context, orgID uuid.UUID) error) TaskFunc {
	return func(ctx context.Context, payload []byte) error {
		var p StudentAlertRecomputeOrgPayload
		if err := json.Unmarshal(payload, &p); err != nil || p.OrganizationID == uuid.Nil {
			// Payload hỏng không bao giờ chạy được: bỏ hẳn, không retry.
			return fmt.Errorf("student alert recompute org: bad payload: %v: %w", err, asynq.SkipRetry)
		}
		return run(ctx, p.OrganizationID)
	}
}

// RegisterStudentAlertRecomputeOrg đăng ký handler và trả hàm xếp task. Task: Timeout = timeout, không retry (người dùng bấm lại
// được, job 06:00 cũng bắt kịp), duy nhất theo tổ chức trong uniqueTTL (phải dài hơn timeout). Tổ chức đã có task chờ / đang chạy: hàm xếp trả
// alreadyQueued (do caller truyền, để tầng service không import gói này).
func RegisterStudentAlertRecomputeOrg(q *Queue, timeout, uniqueTTL time.Duration, alreadyQueued error,
	run func(ctx context.Context, orgID uuid.UUID) error) func(ctx context.Context, orgID uuid.UUID) error {
	q.Handle(TaskStudentAlertRecomputeOrg, HandleStudentAlertRecomputeOrg(run))
	return func(ctx context.Context, orgID uuid.UUID) error {
		err := q.EnqueueUnique(ctx, TaskStudentAlertRecomputeOrg, StudentAlertRecomputeOrgPayload{OrganizationID: orgID},
			studentAlertRecomputeOrgQueue, uniqueTTL, asynq.Timeout(timeout), asynq.MaxRetry(0))
		if errors.Is(err, ErrTaskAlreadyQueued) && alreadyQueued != nil {
			return alreadyQueued
		}
		return err
	}
}
