package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// messageUploadQuotaWindow: cửa sổ trượt của hạn mức byte tải lên.
const messageUploadQuotaWindow = 24 * time.Hour

// Mã lỗi hạn mức tải tệp đính kèm (429). reason trong body: "pending" (quá số tệp chờ gửi) hoặc "daily_bytes".
const (
	MessageUploadQuotaCode       = "ATTACHMENT_QUOTA_EXCEEDED"
	MessageUploadRateLimitedCode = "ATTACHMENT_RATE_LIMITED"
)

// messageUploadQuota: hạn mức mỗi người (MESSAGE_UPLOAD_MAX_PENDING, MESSAGE_UPLOAD_DAILY_BYTES).
type messageUploadQuota struct {
	MaxPending int
	DailyBytes int64
}

func defaultMessageUploadQuota() messageUploadQuota {
	return messageUploadQuota{MaxPending: config.DefaultMessageUploadMaxPending, DailyBytes: config.DefaultMessageUploadDailyBytes}
}

// SetQuota đặt hạn mức tải lên mỗi người; giá trị <= 0 giữ mặc định.
func (s *MessageAttachmentService) SetQuota(maxPending int, dailyBytes int64) {
	if maxPending > 0 {
		s.quota.MaxPending = maxPending
	}
	if dailyBytes > 0 {
		s.quota.DailyBytes = dailyBytes
	}
}

func errPendingQuota(limit int) error {
	return (&apperr.KnownError{Status: http.StatusTooManyRequests, Code: MessageUploadQuotaCode,
		Message: fmt.Sprintf("Bạn đang có %d tệp tải lên chưa gửi. Hãy gửi hoặc chờ tệp cũ hết hạn rồi thử lại.", limit)}).
		WithFields(map[string]any{"reason": "pending", "limit": limit})
}

func errDailyBytesQuota(limit int64) error {
	return (&apperr.KnownError{Status: http.StatusTooManyRequests, Code: MessageUploadQuotaCode,
		Message: fmt.Sprintf("Bạn đã tải lên quá %d MB trong 24 giờ qua. Vui lòng thử lại sau.", limit>>20)}).
		WithFields(map[string]any{"reason": "daily_bytes", "limit": limit})
}

// checkQuota: kiểm sơ bộ (không khoá) trước khi đẩy object lên MinIO.
func (s *MessageAttachmentService) checkQuota(ctx context.Context, uploaderID uuid.UUID, size int64) error {
	pending, bytes, err := s.repo.QuotaUsage(ctx, uploaderID, s.now().Add(-messageUploadQuotaWindow))
	if err != nil {
		return err
	}
	if pending >= int64(s.quota.MaxPending) {
		return errPendingQuota(s.quota.MaxPending)
	}
	if bytes+size > s.quota.DailyBytes {
		return errDailyBytesQuota(s.quota.DailyBytes)
	}
	return nil
}

// createWithinQuota ghi dòng upload, chốt hạn mức trong transaction (hai lần tải song song không cùng lọt).
func (s *MessageAttachmentService) createWithinQuota(ctx context.Context, rec *model.MessageUpload) error {
	err := s.repo.CreateWithinQuota(ctx, rec, s.quota.MaxPending, s.quota.DailyBytes, s.now().Add(-messageUploadQuotaWindow))
	switch {
	case errors.Is(err, repository.ErrMessageUploadPendingLimit):
		return errPendingQuota(s.quota.MaxPending)
	case errors.Is(err, repository.ErrMessageUploadDailyQuota):
		return errDailyBytesQuota(s.quota.DailyBytes)
	}
	return err
}
