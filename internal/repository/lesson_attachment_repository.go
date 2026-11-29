package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// LessonAttachmentRepositoryInterface: CRUD tối thiểu cho bảng lesson_attachments (Discord #9).
type LessonAttachmentRepositoryInterface interface {
	Create(ctx context.Context, attachment *model.LessonAttachment) error
	ListByLessonID(ctx context.Context, lessonID uuid.UUID) ([]model.LessonAttachment, error)
	// GetByLessonAndID lọc theo CẢ lessonID: attachmentId của bài khác (dù có thật) phải là "không thấy",
	// nếu không thì quyền kiểm trên bài A lại cho phép xoá tài liệu của bài B.
	GetByLessonAndID(ctx context.Context, lessonID, attachmentID uuid.UUID) (*model.LessonAttachment, error)
	Delete(ctx context.Context, attachmentID uuid.UUID) error
}

type LessonAttachmentRepository struct {
	db *gorm.DB
}

func NewLessonAttachmentRepository(db *gorm.DB) *LessonAttachmentRepository {
	return &LessonAttachmentRepository{db: db}
}

func (r *LessonAttachmentRepository) Create(ctx context.Context, attachment *model.LessonAttachment) error {
	return r.db.WithContext(ctx).Create(attachment).Error
}

// ListByLessonID: cũ trước mới sau, id làm khoá phụ để thứ tự ổn định khi trùng created_at.
func (r *LessonAttachmentRepository) ListByLessonID(ctx context.Context, lessonID uuid.UUID) ([]model.LessonAttachment, error) {
	var items []model.LessonAttachment
	err := r.db.WithContext(ctx).
		Where("lesson_id = ?", lessonID).
		Order("created_at ASC, id ASC").
		Find(&items).Error
	return items, err
}

func (r *LessonAttachmentRepository) GetByLessonAndID(ctx context.Context, lessonID, attachmentID uuid.UUID) (*model.LessonAttachment, error) {
	var item model.LessonAttachment
	err := r.db.WithContext(ctx).
		Where("id = ? AND lesson_id = ?", attachmentID, lessonID).
		First(&item).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *LessonAttachmentRepository) Delete(ctx context.Context, attachmentID uuid.UUID) error {
	return r.db.WithContext(ctx).Where("id = ?", attachmentID).Delete(&model.LessonAttachment{}).Error
}
