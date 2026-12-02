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

// CreateExternalCapped chèn một bản ghi ngoài CHỈ khi phiên còn dưới maxPerSession bản ghi có source_url. Khoá
// advisory theo phiên trong transaction để hai request thêm song song không cùng vượt giới hạn. false = đã đủ.
func (r *LivestreamRecordingRepository) CreateExternalCapped(ctx context.Context, rec *model.LivestreamRecording, maxPerSession int) (bool, error) {
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "live_rec_external:"+rec.LivestreamSessionID.String()).Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&model.LivestreamRecording{}).
			Where("livestream_session_id = ? AND source_url IS NOT NULL", rec.LivestreamSessionID).Count(&n).Error; err != nil {
			return err
		}
		if n >= int64(maxPerSession) {
			return nil
		}
		created = true
		return tx.Create(rec).Error
	})
	return created && err == nil, err
}

// FailStaleImports chuyển các lần sao 'pending' bắt đầu trước staleBefore (tiến trình đã chết, vd máy chủ khởi động
// lại) sang 'failed' kèm reason, để GV thấy và bấm chạy lại. sessionID nil = mọi phiên (quét lúc khởi động). Chỉ đụng
// dòng đã quá hạn nên chạy được song song trên nhiều instance.
func (r *LivestreamRecordingRepository) FailStaleImports(ctx context.Context, sessionID *uuid.UUID, staleBefore time.Time, reason string) (int64, error) {
	q := r.db.WithContext(ctx).Model(&model.LivestreamRecording{}).
		Where("import_status = 'pending' AND (import_started_at IS NULL OR import_started_at < ?)", staleBefore)
	if sessionID != nil {
		q = q.Where("livestream_session_id = ?", *sessionID)
	}
	res := q.Updates(map[string]interface{}{"import_status": model.RecordingImportFailed, "import_error": reason})
	return res.RowsAffected, res.Error
}

// DeleteExternal xoá mềm một bản ghi ngoài (có source_url) CHỈ khi không có lần lưu đang chạy: điều kiện nằm trong
// chính câu UPDATE nên một lần lưu vừa được nhận song song không bị xoá mất dòng. false = không xoá (đang pending).
func (r *LivestreamRecordingRepository) DeleteExternal(ctx context.Context, id uuid.UUID) (bool, error) {
	res := r.db.WithContext(ctx).
		Where("id = ? AND source_url IS NOT NULL AND import_status <> 'pending'", id).
		Delete(&model.LivestreamRecording{})
	return res.RowsAffected == 1, res.Error
}
