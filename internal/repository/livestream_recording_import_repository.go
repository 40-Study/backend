package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// FindInSession: bản ghi id thuộc phiên sessionID; nil nếu không có (kể cả khi id thuộc phiên khác).
func (r *LivestreamRecordingRepository) FindInSession(ctx context.Context, sessionID, id uuid.UUID) (*model.LivestreamRecording, error) {
	var rec model.LivestreamRecording
	err := r.db.WithContext(ctx).Where("id = ? AND livestream_session_id = ?", id, sessionID).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

// ClaimImport chuyển bản ghi sang import_status 'pending' bằng MỘT câu UPDATE có điều kiện, nên hai request song song
// chỉ một cái thắng (true). Được nhận khi: có source_url, chưa có file_key, và đang none/failed hoặc pending đã quá
// staleBefore (lần chạy trước chết giữa chừng).
func (r *LivestreamRecordingRepository) ClaimImport(ctx context.Context, id uuid.UUID, now, staleBefore time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.LivestreamRecording{}).
		Where("id = ? AND source_url IS NOT NULL AND file_key = ''", id).
		Where("import_status IN ('none','failed') OR (import_status = 'pending' AND (import_started_at IS NULL OR import_started_at < ?))", staleBefore).
		Updates(map[string]interface{}{"import_status": model.RecordingImportPending, "import_error": nil, "import_started_at": now})
	return res.RowsAffected == 1, res.Error
}

// FinishImport ghi kết quả CHỈ khi bản ghi còn 'pending' do đúng lần chạy này nhận (import_started_at khớp): một lần
// chạy cũ bị coi là chết rồi tỉnh lại không được ghi đè kết quả của lần chạy mới.
func (r *LivestreamRecordingRepository) FinishImport(ctx context.Context, id uuid.UUID, startedAt time.Time, updates map[string]interface{}) error {
	return r.db.WithContext(ctx).Model(&model.LivestreamRecording{}).
		Where("id = ? AND import_status = 'pending' AND import_started_at = ?", id, startedAt).
		Updates(updates).Error
}
