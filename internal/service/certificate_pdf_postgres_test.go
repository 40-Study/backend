package service

// PDF chứng chỉ: chứng chỉ cấp từ trước (chưa có PDF) được dựng lười ở lần đọc đầu, lưu bucket private, cột
// certificate_url giữ object key, response trả presigned URL; lần đọc sau chỉ ký lại. Cấp lại sau thu hồi xoá key để
// PDF được dựng lại với ngày cấp mới. Postgres thật; MinIO là fake ghi lại object.

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type fakePDFStore struct {
	objects map[string][]byte
	puts    int
}

func (f *fakePDFStore) PutObject(_ context.Context, bucket, key string, r io.Reader, _ int64, contentType string) error {
	b, _ := io.ReadAll(r)
	if f.objects == nil {
		f.objects = map[string][]byte{}
	}
	f.objects[bucket+"/"+key+"|"+contentType] = b
	f.puts++
	return nil
}

func (f *fakePDFStore) GetPresignedDownloadURL(_ context.Context, bucket, key string, _ time.Duration) (string, error) {
	return "http://minio.test/" + bucket + "/" + key + "?X-Amz-Signature=x", nil
}

func TestCertificatePDF_DungLuoiLuuKeyVaTraURLKy_Postgres(t *testing.T) {
	rc := newRefundCertFixture(t) // chứng chỉ đã cấp khi chưa bật PDF
	ctx := context.Background()
	repo := repository.NewCertificateRepository(rc.db)
	stored, err := repo.GetCertificateByNumber(ctx, rc.number)
	if err != nil || stored == nil || stored.CertificateURL != nil {
		t.Fatalf("chứng chỉ cũ chưa có PDF: %+v err=%v", stored, err)
	}

	store := &fakePDFStore{}
	rc.certSvc.SetPDFStorage(store, "private-bucket")

	list, err := rc.certSvc.GetMyCertificates(ctx, rc.student, 1, 10)
	if err != nil || len(list.Data) != 1 {
		t.Fatalf("danh sách: %+v err=%v", list, err)
	}
	got := list.Data[0]
	wantKey := "certificates/" + stored.ID.String() + ".pdf"
	if got.CertificateURL == nil || !strings.Contains(*got.CertificateURL, "private-bucket/"+wantKey) || got.CertificateURLExpiresAt == nil {
		t.Fatalf("certificate_url phải là presigned URL của PDF + hạn: %+v", got)
	}
	pdf := store.objects["private-bucket/"+wantKey+"|application/pdf"]
	if store.puts != 1 || !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatalf("phải lưu đúng 1 file PDF vào bucket private, puts=%d keys=%v", store.puts, len(store.objects))
	}
	again, _ := repo.GetCertificateByNumber(ctx, rc.number)
	if again.CertificateURL == nil || *again.CertificateURL != wantKey {
		t.Fatalf("cột certificate_url phải giữ object key, nhận %v", again.CertificateURL)
	}

	// Đọc lại (chi tiết + danh sách): không dựng lại PDF, vẫn có URL ký.
	detail, err := rc.certSvc.GetCertificateByID(ctx, stored.ID, rc.student, false)
	if err != nil || detail.CertificateURL == nil || !strings.Contains(*detail.CertificateURL, wantKey) {
		t.Fatalf("chi tiết phải có URL PDF: %+v err=%v", detail, err)
	}
	if _, err := rc.certSvc.GetMyCertificates(ctx, rc.student, 1, 10); err != nil || store.puts != 1 {
		t.Fatalf("đọc lại không được dựng lại PDF, puts=%d err=%v", store.puts, err)
	}

	// Cấp lại sau thu hồi: ngày cấp đổi nên key bị xoá để lần đọc sau dựng PDF mới.
	revokedAt := time.Now().Add(-time.Minute)
	rc.exec("UPDATE certificates SET revoked_at = ? WHERE id = ?", revokedAt, stored.ID)
	cert, _ := repo.GetCertificateByID(ctx, stored.ID)
	done := time.Now()
	enrollment := &model.Enrollment{CompletedAt: &done}
	enrollment.ID = cert.EnrollmentID
	if ok, err := rc.certSvc.reinstateRevoked(ctx, cert, enrollment); err != nil || !ok {
		t.Fatalf("cấp lại: ok=%v err=%v", ok, err)
	}
	reinstated, _ := repo.GetCertificateByID(ctx, stored.ID)
	if reinstated.CertificateURL != nil {
		t.Fatalf("cấp lại phải xoá key PDF cũ, còn %v", *reinstated.CertificateURL)
	}
	if _, err := rc.certSvc.GetCertificateByID(ctx, stored.ID, rc.student, false); err != nil || store.puts != 2 {
		t.Fatalf("sau cấp lại phải dựng PDF mới, puts=%d err=%v", store.puts, err)
	}
}
