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
// Reader trả lỗi thì minio-go huỷ upload (multipart abort) bằng chính ctx; nếu ctx đã huỷ (quá giờ) thì abort đó cũng
// hỏng, nên người gọi dọn thêm bằng CleanupObject với context mới.
func (m *MinioClient) PutStream(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error {
	_, err := m.client.PutObject(ctx, bucket, objectKey, reader, size,
		minio.PutObjectOptions{ContentType: contentType, PartSize: streamPartSize})
	if err != nil {
		return fmt.Errorf("failed to stream object: %w", err)
	}
	return nil
}

// CleanupObject xoá object và mọi multipart upload dở của objectKey. Dùng sau một lần stream thất bại (vd quá giờ: lúc
// đó context của PutStream đã huỷ nên minio-go không tự abort được), với context mới, ngắn.
func (m *MinioClient) CleanupObject(ctx context.Context, bucket, objectKey string) error {
	if err := m.client.RemoveIncompleteUpload(ctx, bucket, objectKey); err != nil {
		return fmt.Errorf("failed to remove incomplete upload: %w", err)
	}
	if err := m.client.RemoveObject(ctx, bucket, objectKey, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("failed to remove object: %w", err)
	}
	return nil
}
