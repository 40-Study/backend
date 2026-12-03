package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"study.com/v1/internal/config"
	"study.com/v1/internal/storage"
)

const aiSubtitleMaxBytes = 512 << 10

// NewAISubtitleFetcher trả hàm tải phụ đề .vtt của video bài học thành văn bản thuần. Chỉ tải từ kho tệp của chính hệ
// thống (URL phải nằm dưới endpoint MinIO nội bộ sau khi quy đổi); URL ngoài bị từ chối để tool không thành đường gọi
// tới máy chủ tuỳ ý.
func NewAISubtitleFetcher(cfg *config.Config) func(ctx context.Context, subtitleURL string) (string, error) {
	if cfg == nil {
		return nil
	}
	base := strings.TrimSuffix(storage.InternalObjectURL(cfg, "", ""), "/")
	base = strings.TrimSuffix(base, "/") + "/"
	client := &http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(ctx context.Context, subtitleURL string) (string, error) {
		internal := storage.InternalizeURL(cfg, strings.TrimSpace(subtitleURL))
		if !strings.HasPrefix(internal, base) || strings.Contains(internal, "..") {
			return "", errors.New("subtitle url outside storage")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, internal, nil)
		if err != nil {
			return "", err
		}
		res, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return "", errors.New("subtitle not readable")
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, aiSubtitleMaxBytes))
		if err != nil {
			return "", err
		}
		return aiVTTText(string(raw)), nil
	}
}
