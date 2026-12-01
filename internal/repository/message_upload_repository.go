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
			Where("id IN ? AND uploader_id = ?", uploadIDs, uploaderID).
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
			WHERE attached_at IS NULL AND created_at < ?
			ORDER BY created_at
			LIMIT ?
			FOR UPDATE SKIP LOCKED
		)
		RETURNING object_key`, cutoff, limit).Scan(&keys).Error
	return keys, err
}
