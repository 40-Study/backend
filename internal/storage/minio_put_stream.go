package storage

import (
	"context"
	"fmt"
	"io"

	"github.com/minio/minio-go/v7"
)

// streamPartSize: cỡ một phần multipart khi stream. minio-go đệm MỘT phần trong RAM; không đặt thì với size = -1 nó
// chọn phần ~512 MiB (đủ cho object 5 TiB), quá nặng cho một lần sao bản ghi.
const streamPartSize = 16 << 20

// PutStream upload từ một stream (size = -1 khi không biết trước) mà không đệm cả file: chỉ một phần 16 MiB trong RAM.
// Reader trả lỗi thì upload bị huỷ (multipart abort), không để lại object dở.
func (m *MinioClient) PutStream(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error {
	_, err := m.client.PutObject(ctx, bucket, objectKey, reader, size,
		minio.PutObjectOptions{ContentType: contentType, PartSize: streamPartSize})
	if err != nil {
		return fmt.Errorf("failed to stream object: %w", err)
	}
	return nil
}
