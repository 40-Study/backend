package service

import (
	"context"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// attachmentObjectStore: phần của storage.MinioClient mà tài liệu đính kèm cần; tách interface để
// test không cần MinIO thật.
type attachmentObjectStore interface {
	PutObject(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error
	DeleteObject(ctx context.Context, bucket, objectKey string) error
	GetPresignedDownloadURL(ctx context.Context, bucket, objectKey string, expires time.Duration) (string, error)
}

// LessonAttachmentService (Discord #9): tài liệu đính kèm của bài học.
//
// Quyền KHÔNG viết lại: đọc đi qua LessonService.resolveLessonByIDLock (cùng luật với GET /lessons/:id
// và nội dung bài: ghi danh / bài preview / chủ khoá / admin, khoá nháp ẩn với người ngoài); ghi đi qua
// requireLessonCourseOwnerOrAdmin (cùng luật với tạo/sửa/xoá nội dung bài, gồm cả khoá chờ duyệt).
//
// Cột file_url lưu OBJECT KEY trong bucket private (MINIO_BUCKET_NAME), không lưu URL: URL công khai
// của bucket private không tải được, còn presigned thì hết hạn, nên chỉ key là giá trị bền.
type LessonAttachmentService struct {
	repo    repository.LessonAttachmentRepositoryInterface
	lessons *LessonService
	store   attachmentObjectStore
	bucket  string
	now     func() time.Time
}

func NewLessonAttachmentService(repo repository.LessonAttachmentRepositoryInterface, lessons *LessonService, store attachmentObjectStore, bucket string) *LessonAttachmentService {
	return &LessonAttachmentService{repo: repo, lessons: lessons, store: store, bucket: bucket, now: time.Now}
}

func (s *LessonAttachmentService) loadLesson(ctx context.Context, lessonID uuid.UUID) (*model.Lesson, error) {
	lesson, err := s.lessons.lessonRepo.GetByID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	if lesson == nil {
		return nil, apperr.NotFound("Không tìm thấy bài học.")
	}
	return lesson, nil
}

// requireWriter: chủ khoá / admin; bài không tồn tại -> 404 trước khi nói gì về quyền.
func (s *LessonAttachmentService) requireWriter(ctx context.Context, lessonID, actorID uuid.UUID, isAdmin bool) error {
	lesson, err := s.loadLesson(ctx, lessonID)
	if err != nil {
		return err
	}
	return requireLessonCourseOwnerOrAdmin(ctx, s.lessons.sectionRepo, s.lessons.courseRepo, lesson, actorID, isAdmin)
}

// List: bài bị khoá với người xem -> ErrLessonLocked (403), khoá không được thấy -> ErrCourseHidden (404).
func (s *LessonAttachmentService) List(ctx context.Context, lessonID, userID uuid.UUID, isAdmin bool) ([]dto.LessonAttachmentDTO, error) {
	lesson, err := s.loadLesson(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	locked, _, _, _, err := s.lessons.resolveLessonByIDLock(ctx, lesson, userID, isAdmin)
	if err != nil {
		return nil, err
	}
	if locked {
		return nil, ErrLessonLocked
	}
	items, err := s.repo.ListByLessonID(ctx, lessonID)
	if err != nil {
		return nil, err
	}
	out := make([]dto.LessonAttachmentDTO, 0, len(items))
	for i := range items {
		d, err := s.toDTO(ctx, &items[i])
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *LessonAttachmentService) Upload(ctx context.Context, lessonID, actorID uuid.UUID, isAdmin bool, file *multipart.FileHeader) (*dto.LessonAttachmentDTO, error) {
	if err := s.requireWriter(ctx, lessonID, actorID, isAdmin); err != nil {
		return nil, err
	}
	if file == nil || file.Size <= 0 {
		return nil, ErrAttachmentFileRequired
	}
	if file.Size > LessonAttachmentMaxBytes {
		return nil, ErrAttachmentTooLarge
	}
	sniffed, err := sniffContentType(file)
	if err != nil {
		return nil, err
	}
	fileType, err := resolveAttachmentType(file.Filename, sniffed)
	if err != nil {
		return nil, err
	}

	objectKey := fmt.Sprintf("lesson-attachments/%s/%s.%s", lessonID, uuid.NewString(), fileType)
	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("cannot open file: %w", err)
	}
	defer src.Close()
	if err := s.store.PutObject(ctx, s.bucket, objectKey, src, file.Size, lessonAttachmentTypes[fileType].mime); err != nil {
		return nil, err
	}

	size := file.Size
	record := &model.LessonAttachment{
		LessonID:      lessonID,
		FileName:      displayFileName(file.Filename),
		FileURL:       objectKey,
		FileType:      &fileType,
		FileSizeBytes: &size,
	}
	if err := s.repo.Create(ctx, record); err != nil {
		// Không để object mồ côi khi ghi DB lỗi; xoá lỗi thì chỉ log, lỗi trả về vẫn là lỗi DB.
		s.removeObject(ctx, objectKey)
		return nil, err
	}
	d, err := s.toDTO(ctx, record)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// Delete: tài liệu không thuộc đúng bài -> 404. Object xoá sau bản ghi và lỗi chỉ log: bản ghi đã mất
// thì không còn đường nào cấp URL tới object, nên object sót lại chỉ tốn chỗ chứ không lộ dữ liệu.
func (s *LessonAttachmentService) Delete(ctx context.Context, lessonID, attachmentID, actorID uuid.UUID, isAdmin bool) error {
	if err := s.requireWriter(ctx, lessonID, actorID, isAdmin); err != nil {
		return err
	}
	item, err := s.repo.GetByLessonAndID(ctx, lessonID, attachmentID)
	if err != nil {
		return err
	}
	if item == nil {
		return apperr.NotFound("Không tìm thấy tài liệu đính kèm.")
	}
	if err := s.repo.Delete(ctx, item.ID); err != nil {
		return err
	}
	s.removeObject(ctx, item.FileURL)
	return nil
}

func (s *LessonAttachmentService) removeObject(ctx context.Context, objectKey string) {
	if err := s.store.DeleteObject(ctx, s.bucket, objectKey); err != nil {
		log.Printf("[WARN] Khong xoa duoc object tai lieu dinh kem %s/%s: %v", s.bucket, objectKey, err)
	}
}

func (s *LessonAttachmentService) toDTO(ctx context.Context, a *model.LessonAttachment) (dto.LessonAttachmentDTO, error) {
	// Lấy mốc hết hạn TRƯỚC khi ký: url_expires_at báo sớm hơn hạn thật vài ms, không bao giờ muộn hơn.
	expiresAt := s.now().Add(LessonAttachmentURLTTL)
	url, err := s.store.GetPresignedDownloadURL(ctx, s.bucket, a.FileURL, LessonAttachmentURLTTL)
	if err != nil {
		return dto.LessonAttachmentDTO{}, err
	}
	var size int64
	if a.FileSizeBytes != nil {
		size = *a.FileSizeBytes
	}
	return dto.LessonAttachmentDTO{
		ID:           a.ID,
		FileName:     a.FileName,
		FileSize:     size,
		MimeType:     attachmentMime(a.FileType),
		URL:          url,
		URLExpiresAt: expiresAt.UTC(),
		CreatedAt:    a.CreatedAt,
	}, nil
}

// displayFileName: chỉ giữ tên (bỏ đường dẫn client gửi kèm) và cắt theo rune cho vừa varchar(255).
// Đổi "\" sang "/" trước: server chạy Linux nên path.Base không coi "\" (tên từ Windows) là phân cách.
func displayFileName(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if utf8.RuneCountInString(name) > 255 {
		name = string([]rune(name)[:255])
	}
	return name
}
