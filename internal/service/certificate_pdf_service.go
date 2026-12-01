package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/certificatepdf"
	"study.com/v1/internal/model"
)

// CertificatePDFURLTTL: hạn presigned GET của file PDF chứng chỉ.
const CertificatePDFURLTTL = 15 * time.Minute

// certificatePDFStore: phần storage.MinioClient mà PDF chứng chỉ cần.
type certificatePDFStore interface {
	PutObject(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error
	GetPresignedDownloadURL(ctx context.Context, bucket, objectKey string, expires time.Duration) (string, error)
}

// certificateURLSetter: repo ghi riêng cột certificate_url (CertificateRepository có; fake trong test cũ thì không,
// khi đó PDF được dựng lại mỗi lần đọc, vẫn đúng chỉ tốn hơn).
type certificateURLSetter interface {
	SetCertificateURL(ctx context.Context, id uuid.UUID, issuedAt time.Time, objectKey string) error
}

type certificatePDFFiles struct {
	store  certificatePDFStore
	bucket string
	now    func() time.Time
}

// SetPDFStorage bật PDF chứng chỉ: dựng lười lần đầu chứng chỉ được đọc (cả chứng chỉ cấp trước bản này), lưu vào
// bucket private, cột certificate_url giữ object key; response trả presigned URL ngắn hạn. nil store = tắt.
func (s *CertificateService) SetPDFStorage(store certificatePDFStore, bucket string) {
	if store == nil {
		s.pdf = nil
		return
	}
	s.pdf = &certificatePDFFiles{store: store, bucket: bucket, now: time.Now}
}

func certificatePDFKey(id uuid.UUID) string { return fmt.Sprintf("certificates/%s.pdf", id) }

// certificatePDFURL trả presigned URL của PDF, dựng + lưu PDF nếu chưa có. Lỗi chỉ log và trả nil: danh sách/chi tiết
// chứng chỉ vẫn xem được, lần đọc sau thử lại. cert phải đã preload User + Course (tên in lên giấy).
func (s *CertificateService) certificatePDFURL(ctx context.Context, cert *model.Certificate) (url *string, expiresAt *time.Time) {
	if s.pdf == nil {
		return cert.CertificateURL, nil
	}
	if cert.CertificateURL != nil && (strings.HasPrefix(*cert.CertificateURL, "http://") || strings.HasPrefix(*cert.CertificateURL, "https://")) {
		return cert.CertificateURL, nil
	}
	key := ""
	if cert.CertificateURL != nil {
		key = *cert.CertificateURL
	}
	if key == "" {
		var err error
		if key, err = s.generateCertificatePDF(ctx, cert); err != nil {
			log.Printf("[certificate] không dựng được PDF cho chứng chỉ %s: %v", cert.ID, err)
			return nil, nil
		}
	}
	exp := s.pdf.now().Add(CertificatePDFURLTTL).UTC()
	signed, err := s.pdf.store.GetPresignedDownloadURL(ctx, s.pdf.bucket, key, CertificatePDFURLTTL)
	if err != nil {
		log.Printf("[certificate] không ký được URL PDF chứng chỉ %s: %v", cert.ID, err)
		return nil, nil
	}
	return &signed, &exp
}

func (s *CertificateService) generateCertificatePDF(ctx context.Context, cert *model.Certificate) (string, error) {
	name := cert.User.UserName
	if cert.User.FullName != nil && strings.TrimSpace(*cert.User.FullName) != "" {
		name = *cert.User.FullName
	}
	data, err := certificatepdf.Render(certificatepdf.Data{
		RecipientName:     name,
		CourseTitle:       cert.Course.Title,
		CertificateNumber: cert.CertificateNumber,
		IssuedAt:          cert.IssuedAt,
	})
	if err != nil {
		return "", err
	}
	key := certificatePDFKey(cert.ID)
	if err := s.pdf.store.PutObject(ctx, s.pdf.bucket, key, bytes.NewReader(data), int64(len(data)), "application/pdf"); err != nil {
		return "", err
	}
	if setter, ok := s.repo.(certificateURLSetter); ok {
		if err := setter.SetCertificateURL(ctx, cert.ID, cert.IssuedAt, key); err != nil {
			return "", err
		}
	}
	cert.CertificateURL = &key
	return key, nil
}
