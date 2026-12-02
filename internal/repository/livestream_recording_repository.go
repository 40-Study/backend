package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// LivestreamRecordingRepository (lane BE-LIVE-GAME, C3): bảng livestream_recordings.
type LivestreamRecordingRepository struct {
	db *gorm.DB
}

func NewLivestreamRecordingRepository(db *gorm.DB) *LivestreamRecordingRepository {
	return &LivestreamRecordingRepository{db: db}
}

// Create chèn dòng giữ chỗ; vi phạm idx_live_rec_one_open nghĩa là phiên đã có bản ghi đang mở.
func (r *LivestreamRecordingRepository) Create(ctx context.Context, rec *model.LivestreamRecording) error {
	return r.db.WithContext(ctx).Create(rec).Error
}

// FindOpen: bản ghi chưa kết thúc của phiên (tối đa một, nhờ partial unique index); nil nếu không có.
func (r *LivestreamRecordingRepository) FindOpen(ctx context.Context, sessionID uuid.UUID) (*model.LivestreamRecording, error) {
	var rec model.LivestreamRecording
	err := r.db.WithContext(ctx).Where("livestream_session_id = ? AND "+model.RecordingOpenStatusesSQL, sessionID).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ListBySession: theo thứ tự phần: part GV nhập (bản ghi ngoài) trước, NULL cuối; rồi đoạn bắt đầu sớm nhất trước, để
// các phần của một buổi phát đúng trình tự.
func (r *LivestreamRecordingRepository) ListBySession(ctx context.Context, sessionID uuid.UUID) ([]model.LivestreamRecording, error) {
	var recs []model.LivestreamRecording
	err := r.db.WithContext(ctx).Where("livestream_session_id = ?", sessionID).
		Order("part ASC NULLS LAST, started_at ASC, id ASC").Find(&recs).Error
	return recs, err
}

// UpdateIfOpen ghi các cột thay đổi CHỈ khi bản ghi còn mở: một lần poll/stop chạy chậm không được ghi đè trạng thái
// cuối (completed/failed) mà lần khác đã chốt.
func (r *LivestreamRecordingRepository) UpdateIfOpen(ctx context.Context, id uuid.UUID, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&model.LivestreamRecording{}).
		Where("id = ? AND "+model.RecordingOpenStatusesSQL, id).Updates(updates).Error
}
