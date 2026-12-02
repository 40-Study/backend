package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// ErrMessageUploadNotFound: id không tồn tại hoặc không phải của người gửi (gộp một lỗi để không dò được tệp người khác).
var ErrMessageUploadNotFound = errors.New("message upload not found")

// ErrMessageUploadAlreadyAttached: tệp đã gắn vào một tin khác (mỗi lần tải lên chỉ gửi được một lần).
var ErrMessageUploadAlreadyAttached = errors.New("message upload already attached")

// MessageUploadRepository: bảng message_uploads (tệp chờ gửi kèm tin nhắn).
type MessageUploadRepository struct {
	db *gorm.DB
}

func NewMessageUploadRepository(db *gorm.DB) *MessageUploadRepository {
	return &MessageUploadRepository{db: db}
}

func (r *MessageUploadRepository) Create(ctx context.Context, u *model.MessageUpload) error {
	return r.db.WithContext(ctx).Create(u).Error
}

// CreateMessageWithUploads ghi tin nhắn và gắn các tệp uploadIDs (của uploaderID, chưa gắn) vào nó trong MỘT
// transaction: khoá các dòng upload FOR UPDATE, kiểm chủ sở hữu + chưa gắn, tạo message_attachments (file_url = object
// key), đánh dấu upload đã gắn. Lỗi bất kỳ thì không có tin nào được tạo. Hai tin gửi song song cùng một upload: tin sau
// chờ khoá rồi thấy attached_at đã có nên nhận ErrMessageUploadAlreadyAttached.
//
// prepare (có thể nil) được gọi với các upload đã khoá, trước khi ghi tin, để người gọi chỉnh tin theo tệp (vd type).
func (r *MessageUploadRepository) CreateMessageWithUploads(ctx context.Context, msg *model.Message, uploaderID uuid.UUID, uploadIDs []uuid.UUID, prepare func([]model.MessageUpload)) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var uploads []model.MessageUpload
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id IN ? AND uploader_id = ? AND object_deleted_at IS NULL", uploadIDs, uploaderID).
			Find(&uploads).Error; err != nil {
			return err
		}
		if len(uploads) != len(uploadIDs) {
			return ErrMessageUploadNotFound
		}
		byID := make(map[uuid.UUID]*model.MessageUpload, len(uploads))
		for i := range uploads {
			if uploads[i].AttachedAt != nil {
				return ErrMessageUploadAlreadyAttached
			}
			byID[uploads[i].ID] = &uploads[i]
		}

		if prepare != nil {
			prepare(uploads)
		}
		if err := tx.Create(msg).Error; err != nil {
			return err
		}
		now := time.Now()
		// Giữ đúng thứ tự client gửi để tệp hiện theo thứ tự người gửi chọn.
		for _, id := range uploadIDs {
			u := byID[id]
			size, mime := u.FileSize, u.MimeType
			att := &model.MessageAttachment{
				MessageID: msg.ID,
				FileName:  u.FileName,
				FileURL:   u.ObjectKey,
				FileSize:  &size,
				MimeType:  &mime,
			}
			if err := tx.Create(att).Error; err != nil {
				return err
			}
		}
		return tx.Model(&model.MessageUpload{}).
			Where("id IN ?", uploadIDs).
			Updates(map[string]interface{}{"attached_at": now, "message_id": msg.ID}).Error
	})
}

// DeleteStaleUnattached xoá tối đa limit dòng upload CHƯA gắn và tạo trước cutoff, trả về object key của chúng để
// người gọi xoá object. Xoá dòng TRƯỚC object: tin đang gắn đúng lúc đó hoặc đã khoá dòng (DELETE chờ, rồi bỏ qua vì
// attached_at đã có), hoặc thấy dòng đã mất và nhận ErrMessageUploadNotFound, nên không bao giờ có tin trỏ tới object
// đã xoá.
func (r *MessageUploadRepository) DeleteStaleUnattached(ctx context.Context, cutoff time.Time, limit int) ([]string, error) {
	var keys []string
	err := r.db.WithContext(ctx).Raw(`
		DELETE FROM message_uploads
		WHERE id IN (
			SELECT id FROM message_uploads
			WHERE attached_at IS NULL AND object_deleted_at IS NULL AND created_at < ?
			ORDER BY created_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING object_key`, cutoff, limit).Scan(&keys).Error
	return keys, err
}

// ErrMessageUploadPendingLimit / ErrMessageUploadDailyQuota: người tải lên đã chạm hạn mức (CreateWithinQuota).
var (
	ErrMessageUploadPendingLimit = errors.New("message upload pending limit reached")
	ErrMessageUploadDailyQuota   = errors.New("message upload daily byte quota reached")
)

// QuotaUsage: số tệp chờ gửi (chưa gắn tin) và tổng byte đã tải lên từ since của một người.
func (r *MessageUploadRepository) QuotaUsage(ctx context.Context, uploaderID uuid.UUID, since time.Time) (pending int64, bytes int64, err error) {
	return quotaUsage(r.db.WithContext(ctx), uploaderID, since)
}

func quotaUsage(db *gorm.DB, uploaderID uuid.UUID, since time.Time) (pending int64, bytes int64, err error) {
	var row struct {
		Pending int64
		Bytes   int64
	}
	err = db.Raw(`SELECT
			COUNT(*) FILTER (WHERE attached_at IS NULL AND object_deleted_at IS NULL) AS pending,
			COALESCE(SUM(file_size) FILTER (WHERE created_at >= ?), 0) AS bytes
		FROM message_uploads WHERE uploader_id = ?`, since, uploaderID).Scan(&row).Error
	return row.Pending, row.Bytes, err
}

// CreateWithinQuota ghi dòng upload chỉ khi người tải lên còn hạn mức: dưới maxPending tệp chờ gửi và tổng byte từ
// since cộng tệp này không quá maxBytes. Khoá advisory theo người tải lên trong transaction nên hai lần tải song song
// không cùng lọt qua hạn mức cuối.
func (r *MessageUploadRepository) CreateWithinQuota(ctx context.Context, u *model.MessageUpload, maxPending int, maxBytes int64, since time.Time) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended(?, 0))`, "message_upload:"+u.UploaderID.String()).Error; err != nil {
			return err
		}
		pending, bytes, err := quotaUsage(tx, u.UploaderID, since)
		if err != nil {
			return err
		}
		if pending >= int64(maxPending) {
			return ErrMessageUploadPendingLimit
		}
		if bytes+u.FileSize > maxBytes {
			return ErrMessageUploadDailyQuota
		}
		return tx.Create(u).Error
	})
}

// PurgeUploadsOfRemovedMessages đánh dấu object_deleted_at cho tối đa limit dòng upload đã gắn vào tin không còn đọc
// được: tin đã xoá (mềm hoặc mất hẳn) hoặc hội thoại đã xoá (vd xoá nhóm). Trả object key để người gọi xoá object. Dòng
// được giữ lại (DeletePurgedBefore xoá sau 24 giờ) để hạn mức byte 24 giờ vẫn tính tệp đó. Rời hội thoại không tính:
// những người còn lại vẫn đọc tin.
func (r *MessageUploadRepository) PurgeUploadsOfRemovedMessages(ctx context.Context, limit int) ([]string, error) {
	var keys []string
	err := r.db.WithContext(ctx).Raw(`
		UPDATE message_uploads SET object_deleted_at = NOW()
		WHERE id IN (
			SELECT mu.id FROM message_uploads mu
			LEFT JOIN messages m ON m.id = mu.message_id
			LEFT JOIN conversations c ON c.id = m.conversation_id
			WHERE mu.attached_at IS NOT NULL AND mu.message_id IS NOT NULL AND mu.object_deleted_at IS NULL
			  AND (m.id IS NULL OR m.deleted_at IS NOT NULL OR c.id IS NULL OR c.deleted_at IS NOT NULL)
			ORDER BY mu.created_at
			LIMIT ?
			FOR UPDATE OF mu SKIP LOCKED
		)
		RETURNING object_key`, limit).Scan(&keys).Error
	return keys, err
}

// DeletePurgedBefore xoá tối đa limit dòng đã xoá object và tạo trước cutoff (đã ra khỏi cửa sổ hạn mức byte).
func (r *MessageUploadRepository) DeletePurgedBefore(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	res := r.db.WithContext(ctx).Exec(`
		DELETE FROM message_uploads
		WHERE id IN (
			SELECT id FROM message_uploads
			WHERE object_deleted_at IS NOT NULL AND created_at < ?
			ORDER BY created_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)`, cutoff, limit)
	return int(res.RowsAffected), res.Error
}

// MarkPendingDeleted: người tải lên gỡ một tệp CHƯA gửi. Đánh dấu object_deleted_at (dòng còn tính vào hạn mức byte
// 24 giờ nhưng thôi tính là tệp chờ gửi) và trả object key để xoá object. Tệp của người khác, đã gửi, hoặc đã gỡ thì
// ErrMessageUploadNotFound. Gửi tin cùng lúc: hai bên tranh khoá dòng; bên sau thấy điều kiện không còn đúng.
func (r *MessageUploadRepository) MarkPendingDeleted(ctx context.Context, uploaderID, uploadID uuid.UUID) (string, error) {
	var keys []string
	err := r.db.WithContext(ctx).Raw(`
		UPDATE message_uploads SET object_deleted_at = NOW()
		WHERE id = ? AND uploader_id = ? AND attached_at IS NULL AND object_deleted_at IS NULL
		RETURNING object_key`, uploadID, uploaderID).Scan(&keys).Error
	if err != nil {
		return "", err
	}
	if len(keys) == 0 {
		return "", ErrMessageUploadNotFound
	}
	return keys[0], nil
}
