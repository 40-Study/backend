package service

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"study.com/v1/internal/hlsauth"
)

const aiSubtitleMaxBytes = 512 << 10

// AISubtitleStore: phần kho tệp mà tool cần để đọc phụ đề (storage.MinioClient thoả).
type AISubtitleStore interface {
	GetDefaultBucket() string
	StatObject(ctx context.Context, bucket, objectKey string) (minio.ObjectInfo, error)
	GetObject(ctx context.Context, bucket, objectKey string) (io.ReadCloser, error)
}

// aiSubtitleObjectKey rút khoá object của phụ đề từ subtitle_url. Nhận hai dạng mà hệ thống tự sinh: URL ký
// "/api/hls/object?key=..." (dạng LessonService trả cho người xem) và URL kho tệp đã lưu trỏ vào bucket video. Khoá
// phải qua hlsauth.AllowedObjectKey (chỉ tệp .vtt, không có ".."), nên không đọc được video hay tệp khác.
func aiSubtitleObjectKey(subtitleURL string) (string, bool) {
	raw := strings.TrimSpace(subtitleURL)
	if u, err := url.Parse(raw); err == nil && u.Host == "" && u.Path == "/api/hls/object" {
		key := u.Query().Get("key")
		return key, hlsauth.AllowedObjectKey(key)
	}
	return hlsauth.ObjectKey(raw)
}

// NewAISubtitleFetcher trả hàm đọc phụ đề .vtt của video bài học thành văn bản thuần. Chỉ đọc đúng một bucket đã cấu
// hình (bucket video của hệ thống) qua kho tệp, không gọi HTTP tới URL do giảng viên nhập: URL ngoài, bucket khác hay
// tệp không phải .vtt đều bị từ chối.
func NewAISubtitleFetcher(store AISubtitleStore) func(ctx context.Context, subtitleURL string) (string, error) {
	if store == nil {
		return nil
	}
	return func(ctx context.Context, subtitleURL string) (string, error) {
		key, ok := aiSubtitleObjectKey(subtitleURL)
		bucket := store.GetDefaultBucket()
		if !ok || bucket == "" {
			return "", errors.New("subtitle is not a stored .vtt object")
		}
		info, err := store.StatObject(ctx, bucket, key)
		if err != nil {
			return "", err
		}
		if info.Size > aiSubtitleMaxBytes {
			return "", errors.New("subtitle too large")
		}
		reader, err := store.GetObject(ctx, bucket, key)
		if err != nil {
			return "", err
		}
		defer reader.Close()
		raw, err := io.ReadAll(io.LimitReader(reader, aiSubtitleMaxBytes))
		if err != nil {
			return "", err
		}
		return aiVTTText(string(raw)), nil
	}
}
