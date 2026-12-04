package service

// org_contract_file_service.go: tệp hợp đồng. Tệp nằm ở bucket PRIVATE (MINIO_BUCKET_NAME, như tài liệu bài học), DB
// chỉ giữ object key; tải xuống qua link ký hết hạn ngắn (GetPresignedDownloadURL dùng endpoint công khai của MinIO). Cùng
// whitelist loại tệp và giới hạn 4 MB với tài liệu đính kèm bài học (kiểm bằng magic bytes, không tin Content-Type client).

import (
	"context"
	"fmt"
	"log"
	"mime/multipart"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// UploadFile: gắn tệp cho hợp đồng (thay tệp cũ nếu có). Hợp đồng đã chấm dứt vẫn được bổ sung bản scan.
func (s *OrgContractService) UploadFile(ctx context.Context, actor OrgActor, orgID, id uuid.UUID, file *multipart.FileHeader) (*dto.OrgContractResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractWritePerms, true); err != nil {
		return nil, err
	}
	c, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrOrgContractNotFound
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
	key := fmt.Sprintf("org-contracts/%s/%s/%s.%s", orgID, id, uuid.NewString(), fileType)
	src, err := file.Open()
	if err != nil {
		return nil, fmt.Errorf("cannot open file: %w", err)
	}
	defer src.Close()
	if err := s.store.PutObject(ctx, s.bucket, key, src, file.Size, lessonAttachmentTypes[fileType].mime); err != nil {
		return nil, err
	}
	old := c.FileKey
	name, size := displayFileName(file.Filename), file.Size
	c.FileKey, c.FileName, c.FileSizeBytes = &key, &name, &size
	if err := s.repo.Save(ctx, c); err != nil {
		s.removeObject(ctx, &key) // không để object mồ côi khi ghi DB lỗi
		return nil, err
	}
	s.removeObject(ctx, old)
	return s.row(ctx, orgID, id)
}

// DeleteFile: gỡ tệp khỏi hợp đồng (hợp đồng không có tệp thì không đổi gì).
func (s *OrgContractService) DeleteFile(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) (*dto.OrgContractResponse, error) {
	if err := s.access.require(ctx, actor, orgID, orgContractWritePerms, true); err != nil {
		return nil, err
	}
	c, err := s.repo.Get(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, ErrOrgContractNotFound
	}
	old := c.FileKey
	c.FileKey, c.FileName, c.FileSizeBytes = nil, nil, nil
	if err := s.repo.Save(ctx, c); err != nil {
		return nil, err
	}
	s.removeObject(ctx, old)
	return s.row(ctx, orgID, id)
}

// FileURL: link tải ký sẵn cho người có quyền xem hợp đồng hoặc chủ hồ sơ của hợp đồng.
func (s *OrgContractService) FileURL(ctx context.Context, actor OrgActor, orgID, id uuid.UUID) (*dto.OrgContractFileURL, error) {
	row, err := s.repo.GetRow(ctx, orgID, id)
	if err != nil {
		return nil, err
	}
	if err := s.visible(ctx, actor, orgID, row); err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrOrgContractNotFound
	}
	if row.FileKey == nil {
		return nil, ErrOrgContractNoFile
	}
	// Lấy mốc hết hạn TRƯỚC khi ký: url_expires_at báo sớm hơn hạn thật vài ms, không bao giờ muộn hơn.
	expiresAt := s.now().Add(LessonAttachmentURLTTL)
	url, err := s.store.GetPresignedDownloadURL(ctx, s.bucket, *row.FileKey, LessonAttachmentURLTTL)
	if err != nil {
		return nil, err
	}
	name := ""
	if row.FileName != nil {
		name = *row.FileName
	}
	return &dto.OrgContractFileURL{URL: url, URLExpiresAt: expiresAt.UTC(), FileName: name}, nil
}

// removeObject: xoá object, lỗi chỉ log (bản ghi đã không còn trỏ tới object nên object sót chỉ tốn chỗ, không lộ dữ liệu).
func (s *OrgContractService) removeObject(ctx context.Context, key *string) {
	if key == nil || s.store == nil {
		return
	}
	if err := s.store.DeleteObject(ctx, s.bucket, *key); err != nil {
		log.Printf("[WARN] Khong xoa duoc object hop dong %s/%s: %v", s.bucket, *key, err)
	}
}
