package storage

import (
	"fmt"
	"log"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"study.com/v1/internal/config"
)

// defaultMinioRegion là region mặc định của MinIO khi server không đặt MINIO_REGION.
const defaultMinioRegion = "us-east-1"

// Chữ ký SigV4 của presigned URL phủ header host (X-Amz-SignedHeaders=host) và đường dẫn. Ký bằng client nội bộ rồi
// đổi host sang MINIO_PUBLIC_ENDPOINT làm MinIO trả SignatureDoesNotMatch. Vì vậy URL ký sẵn phải được ký NGAY TỪ ĐẦU
// với host công khai: client này dựng từ MINIO_PUBLIC_ENDPOINT, cùng credentials, kèm Region tường minh. Có Region thì
// minio-go không gọi GetBucketLocation khi ký (xem getBucketLocation trong bucket-cache.go), nên container không cần
// với tới host công khai; mọi request thật (upload, stat, ...) vẫn đi bằng client nội bộ.
//
// SDK chỉ nhận host[:port], không nhận path. Chữ ký cũng gắn với path nên không thể thêm/bớt tiền tố path sau khi ký
// (reverse proxy cắt tiền tố làm MinIO thấy path khác path đã ký). Do đó MINIO_PUBLIC_ENDPOINT có path (https://cdn/x/minio)
// chỉ dùng được cho URL không chữ ký (PublicizeURL); URL ký sẵn bỏ phần path và MinIO phải được phục vụ ở gốc của host.

// minioRegion trả về region của MinIO: MINIO_REGION, rỗng thì mặc định của MinIO.
func minioRegion(cfg *config.Config) string {
	if region := strings.TrimSpace(cfg.MinioRegion); region != "" {
		return region
	}
	return defaultMinioRegion
}

// newPresignClient dựng client ký URL theo MINIO_PUBLIC_ENDPOINT. Trả về (nil, nil) khi chưa cấu hình endpoint công khai
// hoặc giá trị không hợp lệ (không phải http(s)://host): khi đó caller ký bằng client nội bộ như trước. Giá trị sai chỉ
// cảnh báo, không dừng khởi động: một lần deploy sập còn tệ hơn link presigned hỏng.
func newPresignClient(cfg *config.Config) (*minio.Client, error) {
	public := publicBaseURL(cfg)
	if public == "" {
		return nil, nil
	}
	u, err := url.Parse(public)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		log.Printf("[storage] WARNING: invalid MINIO_PUBLIC_ENDPOINT %q (want http(s)://host[:port]); presigned URLs fall back to being signed for the internal endpoint and will not work from outside.", public)
		return nil, nil
	}
	if u.Path != "" || u.RawQuery != "" {
		log.Printf("[storage] WARNING: MINIO_PUBLIC_ENDPOINT %q has a path/query; presigned URLs are signed for %s://%s only (a signature cannot survive a path rewrite), so MinIO must be served at the root of that host. Unsigned object URLs keep the path.", public, u.Scheme, u.Host)
	}
	client, err := minio.New(u.Host, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.MinioAccessKey, cfg.MinioSecretKey, ""),
		Secure: u.Scheme == "https",
		Region: minioRegion(cfg),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create minio presign client: %w", err)
	}
	return client, nil
}

// signer trả về client dùng để ký presigned URL: client công khai nếu đã cấu hình, ngược lại client nội bộ.
func (m *MinioClient) signer() *minio.Client {
	if m.presignClient != nil {
		return m.presignClient
	}
	return m.client
}
