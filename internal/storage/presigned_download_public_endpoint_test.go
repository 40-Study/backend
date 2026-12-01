package storage

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/config"
)

// URL tải tài liệu bài học (LessonAttachmentService -> GetPresignedDownloadURL) đi qua MINIO_PUBLIC_ENDPOINT: có biến thì
// host trả ra là host công khai; không có biến thì là địa chỉ nội bộ MINIO_HOST:MINIO_PORT (vd http://localhost:9000 ở dev),
// tức URL "localhost:9000" trên máy QA là do cấu hình môi trường, không phải code bỏ qua biến.
func TestGetPresignedDownloadURL_DungMinioPublicEndpoint(t *testing.T) {
	srv := httptest.NewServer(newFakeS3())
	defer srv.Close()
	internal := srv.URL // http://127.0.0.1:<port>

	public := newClientFor(t, srv, config.Config{MinioPublicEndpoint: "https://cdn.example.test/"})
	got, err := public.GetPresignedDownloadURL(t.Context(), "videos", "lesson-attachments/a/b.pdf", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "https://cdn.example.test/videos/lesson-attachments/a/b.pdf?") || strings.Contains(got, internal) {
		t.Fatalf("có MINIO_PUBLIC_ENDPOINT: url=%s, muốn host công khai https://cdn.example.test", got)
	}

	bare := newClientFor(t, srv, config.Config{})
	got, err = bare.GetPresignedDownloadURL(t.Context(), "videos", "lesson-attachments/a/b.pdf", 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, internal+"/videos/lesson-attachments/a/b.pdf?") {
		t.Fatalf("không có MINIO_PUBLIC_ENDPOINT: url=%s, muốn địa chỉ nội bộ %s", got, internal)
	}
}
