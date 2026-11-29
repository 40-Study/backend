package service

import (
	"context"
	"log"
	"time"

	"study.com/v1/internal/config"
)

// learningRetentionBatch: số dòng xoá mỗi lô (xem DeleteEventsBefore).
const learningRetentionBatch = 5000

// PurgeOldEvents (job nền hằng ngày, fix/learning-sessions-hardening): xoá sự kiện thô cũ hơn `retentionDays` ngày.
// Giữ learning_sessions (điểm, nhãn, active_seconds đã chốt) nên focus series / báo cáo phụ huynh vẫn đúng; heatmap tua
// lại của giảng viên chỉ còn phản ánh `retentionDays` ngày gần nhất. retentionDays <= 0 dùng mặc định của config.
func (s *LearningSessionService) PurgeOldEvents(ctx context.Context, retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		retentionDays = config.DefaultLearningEventRetentionDays
	}
	cutoff := s.now().AddDate(0, 0, -retentionDays)
	var total int64
	for {
		n, err := s.repo.DeleteEventsBefore(ctx, cutoff, learningRetentionBatch)
		total += n
		if err != nil {
			return total, err
		}
		if n < learningRetentionBatch {
			break
		}
	}
	if total > 0 {
		log.Printf("[LEARNING] đã xoá %d sự kiện thô cũ hơn %d ngày", total, retentionDays)
	}
	return total, nil
}

// learningRetentionTimeout: chặn một lần dọn treo vô hạn khi DB chậm.
const learningRetentionTimeout = 30 * time.Minute

// RunEventRetention: hàm cho scheduler asynq (lỗi trả về để asynq ghi nhận/thử lại).
func (s *LearningSessionService) RunEventRetention(ctx context.Context, retentionDays int) error {
	ctx, cancel := context.WithTimeout(ctx, learningRetentionTimeout)
	defer cancel()
	_, err := s.PurgeOldEvents(ctx, retentionDays)
	return err
}
