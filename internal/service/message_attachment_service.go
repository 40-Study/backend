package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// MessageAttachmentMaxBytes: cùng mốc với tài liệu bài học (LessonAttachmentMaxBytes) vì cùng bị BodyLimit 4 MiB của
// Fiber chặn trước khi tới handler.
const MessageAttachmentMaxBytes = LessonAttachmentMaxBytes

// MessageAttachmentURLTTL: hạn presigned GET của tệp đính kèm tin nhắn.
const MessageAttachmentURLTTL = 15 * time.Minute

// MessageUploadStaleAfter: tệp đã tải lên mà không gửi kèm tin nào sau ngần này thì bị dọn (object + dòng).
const MessageUploadStaleAfter = 24 * time.Hour

// messageUploadCleanupBatch: số dòng tối đa xoá mỗi lượt dọn (lượt sau dọn tiếp).
const messageUploadCleanupBatch = 500

// messageAttachmentTypes: whitelist của tài liệu bài học thêm ảnh gif/webp (ảnh chat hay gặp). Vẫn không có html/svg.
var messageAttachmentTypes = func() map[string]attachmentFileType {
	m := make(map[string]attachmentFileType, len(lessonAttachmentTypes)+2)
	for k, v := range lessonAttachmentTypes {
		m[k] = v
	}
	m["gif"] = attachmentFileType{mime: "image/gif", sniffPrefix: "image/gif"}
	m["webp"] = attachmentFileType{mime: "image/webp", sniffPrefix: "image/webp"}
	return m
}()

var (
	ErrMessageAttachmentTypeNotAllowed = apperr.BadRequestCode("ATTACHMENT_TYPE_NOT_ALLOWED",
		"Chỉ nhận ảnh (png, jpg, gif, webp), PDF, Word/Excel/PowerPoint (docx, xlsx, pptx), zip, txt.")
	ErrMessageAttachmentNotFound = &apperr.KnownError{Status: http.StatusNotFound, Code: "ATTACHMENT_NOT_FOUND",
		Message: "Không tìm thấy tệp đính kèm."}
	ErrMessageAttachmentUsed    = apperr.ConflictCode("ATTACHMENT_ALREADY_USED", "Tệp đính kèm đã được gửi trong một tin khác.")
	ErrMessageAttachmentTooMany = apperr.BadRequestCode("TOO_MANY_ATTACHMENTS",
		fmt.Sprintf("Mỗi tin nhắn đính kèm tối đa %d tệp.", dto.MaxMessageAttachments))
	ErrMessageAttachmentsUnavailable = &apperr.KnownError{Status: http.StatusServiceUnavailable,
		Code: "ATTACHMENTS_UNAVAILABLE", Message: "Chưa bật gửi tệp đính kèm."}
)

// messageUploadStore: phần repository.MessageUploadRepository mà service dùng (test dùng repo thật trên Postgres).
type messageUploadStore interface {
	QuotaUsage(ctx context.Context, uploaderID uuid.UUID, since time.Time) (pending int64, bytes int64, err error)
	CreateWithinQuota(ctx context.Context, u *model.MessageUpload, maxPending int, maxBytes int64, since time.Time) error
	CreateMessageWithUploads(ctx context.Context, msg *model.Message, uploaderID uuid.UUID, uploadIDs []uuid.UUID, prepare func([]model.MessageUpload)) error
	DeleteStaleUnattached(ctx context.Context, cutoff time.Time, limit int) ([]string, error)
	PurgeUploadsOfRemovedMessages(ctx context.Context, limit int) ([]string, error)
	DeletePurgedBefore(ctx context.Context, cutoff time.Time, limit int) (int, error)
	MarkPendingDeleted(ctx context.Context, uploaderID, uploadID uuid.UUID) (string, error)
}

// MessageAttachmentService: tải tệp lên trước khi gửi tin, gắn vào tin, cấp presigned URL lúc đọc, dọn tệp mồ côi.
// Quyền tải về đi theo quyền đọc tin: URL chỉ được cấp trên các đường đã kiểm người gọi là thành viên hội thoại
// (danh sách/gửi/tìm tin, gói realtime trên kênh conversation:<id> mà ws authorizer chỉ cho thành viên đăng ký).
type MessageAttachmentService struct {
	repo   messageUploadStore
	store  attachmentObjectStore
	bucket string
	now    func() time.Time
	quota  messageUploadQuota
}

func NewMessageAttachmentService(repo messageUploadStore, store attachmentObjectStore, bucket string) *MessageAttachmentService {
	return &MessageAttachmentService{repo: repo, store: store, bucket: bucket, now: time.Now, quota: defaultMessageUploadQuota()}
}

// Upload kiểm kích thước + loại (đuôi trong whitelist VÀ magic bytes khớp), đưa vào bucket private và ghi dòng chờ.
func (s *MessageAttachmentService) Upload(ctx context.Context, uploaderID uuid.UUID, file *multipart.FileHeader) (*dto.MessageUploadResponse, error) {
	if file == nil || file.Size <= 0 {
		return nil, ErrAttachmentFileRequired
	}
	if file.Size > MessageAttachmentMaxBytes {
		return nil, ErrAttachmentTooLarge
	}
	sniffed, err := sniffContentType(file)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(file.Filename), "."))
	t, ok := messageAttachmentTypes[ext]
	if !ok || !strings.HasPrefix(strings.ToLower(sniffed), t.sniffPrefix) {
		return nil, ErrMessageAttachmentTypeNotAllowed
	}

	// Kiểm hạn mức trước khi đẩy lên MinIO để người đã hết hạn mức không tốn băng thông/lưu trữ; chốt lại lúc ghi dòng.
	if err := s.checkQuota(ctx, uploaderID, file.Size); err != nil {
		return nil, err
	}

	objectKey := fmt.Sprintf("message-attachments/%s/%s.%s", uploaderID, uuid.NewString(), ext)
	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("cannot open file: %w", err)
	}
	defer src.Close()
	if err := s.store.PutObject(ctx, s.bucket, objectKey, src, file.Size, t.mime); err != nil {
		return nil, err
	}
	rec := &model.MessageUpload{
		UploaderID: uploaderID,
		ObjectKey:  objectKey,
		FileName:   displayFileName(file.Filename),
		MimeType:   t.mime,
		FileSize:   file.Size,
	}
	if err := s.createWithinQuota(ctx, rec); err != nil {
		s.removeObject(ctx, objectKey)
		return nil, err
	}
	return &dto.MessageUploadResponse{UploadID: rec.ID, FileName: rec.FileName, MimeType: rec.MimeType, FileSize: rec.FileSize, CreatedAt: rec.CreatedAt}, nil
}

// CleanupStale (job nền mỗi giờ) dọn hai loại tệp, theo lô cho tới khi hết:
//   - chưa gắn tin nào quá MessageUploadStaleAfter;
//   - đã gắn vào tin không còn đọc được (tin đã xoá, hội thoại đã xoá): xoá object, giữ dòng (đánh dấu object_deleted_at).
//
// Sau đó xoá hẳn các dòng đã xoá object mà đã ra khỏi cửa sổ hạn mức 24 giờ. Trả số object đã xoá.
//
// Xoá tin/nhóm không gọi MinIO (MinIO chậm không làm hỏng thao tác xoá); object đi theo lượt dọn kế tiếp. Lỗi xoá object
// chỉ log (dòng đã mất hoặc đã đánh dấu nên không còn đường cấp URL tới object, sót lại chỉ tốn chỗ).
func (s *MessageAttachmentService) CleanupStale(ctx context.Context) (int, error) {
	now := s.now()
	cutoff := now.Add(-MessageUploadStaleAfter)
	stale, err := s.drain(ctx, func(limit int) ([]string, error) { return s.repo.DeleteStaleUnattached(ctx, cutoff, limit) })
	if err != nil {
		return stale, err
	}
	removed, err := s.drain(ctx, func(limit int) ([]string, error) { return s.repo.PurgeUploadsOfRemovedMessages(ctx, limit) })
	if err != nil {
		return stale + removed, err
	}
	quotaCutoff := now.Add(-messageUploadQuotaWindow)
	for {
		n, err := s.repo.DeletePurgedBefore(ctx, quotaCutoff, messageUploadCleanupBatch)
		if err != nil || n < messageUploadCleanupBatch {
			return stale + removed, err
		}
	}
}

// DeletePending: người tải lên gỡ một tệp chưa gửi. Tệp thôi tính vào số tệp chờ gửi ngay (vẫn tính vào byte 24 giờ),
// object bị xoá theo kiểu cố gắng (lỗi chỉ log, chờ tối đa 5 giây). Tệp của người khác/đã gửi/đã gỡ: 404.
func (s *MessageAttachmentService) DeletePending(ctx context.Context, uploaderID, uploadID uuid.UUID) error {
	key, err := s.repo.MarkPendingDeleted(ctx, uploaderID, uploadID)
	if errors.Is(err, repository.ErrMessageUploadNotFound) {
		return ErrMessageAttachmentNotFound
	}
	if err != nil {
		return err
	}
	rmCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.removeObject(rmCtx, key)
	return nil
}

// drain gọi next theo lô messageUploadCleanupBatch, xoá object của từng key, dừng khi một lô không đầy.
func (s *MessageAttachmentService) drain(ctx context.Context, next func(limit int) ([]string, error)) (int, error) {
	total := 0
	for {
		keys, err := next(messageUploadCleanupBatch)
		if err != nil {
			return total, err
		}
		for _, k := range keys {
			s.removeObject(ctx, k)
		}
		total += len(keys)
		if len(keys) < messageUploadCleanupBatch {
			return total, nil
		}
	}
}

// attachmentResponse: file_url lưu object key -> presigned GET; dòng cũ đã lưu URL đầy đủ thì trả nguyên. Ký lỗi thì
// trả file_url rỗng (tin vẫn đọc được, chỉ tệp đó chưa tải được) và log.
func (s *MessageAttachmentService) attachmentResponse(ctx context.Context, a model.MessageAttachment) dto.MessageAttachmentResponse {
	out := dto.MessageAttachmentResponse{ID: a.ID, FileName: a.FileName, FileURL: a.FileURL, FileSize: a.FileSize,
		MimeType: a.MimeType, ThumbnailURL: a.ThumbnailURL}
	if s == nil || strings.HasPrefix(a.FileURL, "http://") || strings.HasPrefix(a.FileURL, "https://") {
		return out
	}
	expiresAt := s.now().Add(MessageAttachmentURLTTL).UTC()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	url, err := s.store.GetPresignedDownloadURL(ctx, s.bucket, a.FileURL, MessageAttachmentURLTTL)
	if err != nil {
		log.Printf("[WARN] không ký được URL tệp đính kèm tin nhắn %s: %v", a.ID, err)
		out.FileURL = ""
		return out
	}
	out.FileURL, out.URLExpiresAt = url, &expiresAt
	return out
}

func (s *MessageAttachmentService) removeObject(ctx context.Context, objectKey string) {
	if err := s.store.DeleteObject(ctx, s.bucket, objectKey); err != nil {
		log.Printf("[WARN] Khong xoa duoc object tep dinh kem tin nhan %s/%s: %v", s.bucket, objectKey, err)
	}
}

// messageTypeForUploads: tin không khai type mà toàn ảnh thì IMAGE, có tệp khác thì FILE.
func messageTypeForUploads(uploads []model.MessageUpload) model.MessageType {
	for _, u := range uploads {
		if !strings.HasPrefix(u.MimeType, "image/") {
			return model.MessageTypeFile
		}
	}
	return model.MessageTypeImage
}
