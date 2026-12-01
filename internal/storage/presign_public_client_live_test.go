//go:build minio_live

package storage

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"study.com/v1/internal/config"
)

// Kiểm với MinIO thật; chỉ biên dịch khi có build tag minio_live nên không bao giờ chạy hay SKIP trong `go test` thường.
// Chạy:
//
//	MINIO_PRESIGN_IT_INTERNAL=127.0.0.1:9000 MINIO_PRESIGN_IT_PUBLIC=http://localhost:9000 \
//	MINIO_PRESIGN_IT_ACCESS_KEY=... MINIO_PRESIGN_IT_SECRET_KEY=... MINIO_PRESIGN_IT_BUCKET=<bucket đã tồn tại> \
//	go test -tags minio_live ./internal/storage/ -run MinioThat -v
//
// Host nội bộ và công khai phải khác chuỗi (127.0.0.1 so với localhost) để tái hiện lỗi đổi host sau khi ký.
func TestPresignedURL_MinioThat_HostCongKhaiKhacNoiBo(t *testing.T) {
	internal, public := os.Getenv("MINIO_PRESIGN_IT_INTERNAL"), os.Getenv("MINIO_PRESIGN_IT_PUBLIC")
	access, secret, bucket := os.Getenv("MINIO_PRESIGN_IT_ACCESS_KEY"), os.Getenv("MINIO_PRESIGN_IT_SECRET_KEY"), os.Getenv("MINIO_PRESIGN_IT_BUCKET")
	if internal == "" || public == "" || access == "" || secret == "" || bucket == "" {
		t.Fatal("đặt MINIO_PRESIGN_IT_{INTERNAL,PUBLIC,ACCESS_KEY,SECRET_KEY,BUCKET} khi chạy với tag minio_live")
	}
	host, port, _ := strings.Cut(internal, ":")
	cfg := config.Config{MinioHost: host, MinioPort: port, MinioAccessKey: access, MinioSecretKey: secret, MinioPublicEndpoint: public}
	m, err := NewMinioClient(&cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	key := "presign-it/" + time.Now().Format("20060102150405") + ".txt"
	body := []byte("presign-live-check")
	mpKey := key + ".mp"
	t.Cleanup(func() {
		_ = m.DeleteObject(context.Background(), bucket, key)
		_ = m.DeleteObject(context.Background(), bucket, mpKey)
	})
	if err := m.PutObject(ctx, bucket, key, bytes.NewReader(body), int64(len(body)), "text/plain"); err != nil {
		t.Fatal(err)
	}
	httpClient := &http.Client{Timeout: 15 * time.Second}

	got, err := m.GetPresignedDownloadURL(ctx, bucket, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := url.Parse(got); u.Host == internal {
		t.Fatalf("host ký phải là host công khai, url host=%s", u.Host)
	}
	resp, err := httpClient.Get(got)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(data, body) {
		t.Fatalf("download presigned: status=%d body=%q", resp.StatusCode, data)
	}

	// Part upload đa phần.
	uploadID, err := m.InitMultipartUpload(ctx, bucket, mpKey, "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.AbortMultipartUpload(context.Background(), bucket, mpKey, uploadID) })
	partURL, err := m.GetPresignedUploadURL(ctx, bucket, mpKey, uploadID, 1)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPut, partURL, bytes.NewReader(body))
	presp, err := httpClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	presp.Body.Close()
	if presp.StatusCode != http.StatusOK {
		t.Fatalf("upload part presigned: status=%d", presp.StatusCode)
	}
	etag := strings.Trim(presp.Header.Get("ETag"), `"`)
	if _, err := m.CompleteMultipartUpload(ctx, bucket, mpKey, uploadID, []CompletePart{{PartNumber: 1, ETag: etag}}); err != nil {
		t.Fatal(err)
	}
}
