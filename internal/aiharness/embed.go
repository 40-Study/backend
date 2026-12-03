package aiharness

import (
	"context"
	"errors"
	"fmt"
)

// ErrEmbeddingUnavailable: harness chưa cấu hình route embedding (503) — người gọi dùng xếp hạng từ khoá.
var ErrEmbeddingUnavailable = errors.New("ai harness embedding unavailable")

// EmbedMaxTexts: số đoạn văn tối đa mỗi lần gọi /v1/embed.
const EmbedMaxTexts = 64

type embedBody struct {
	Texts []string `json:"texts"`
}

type embedResult struct {
	Model   string      `json:"model"`
	Vectors [][]float64 `json:"vectors"`
}

// Embed gọi POST /v1/embed (ký HMAC như mọi request khác) và trả một vector cho mỗi đoạn văn, đúng thứ tự.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float64, error) {
	if c == nil || c.cfg.URL == "" || c.cfg.Secret == "" {
		return nil, ErrEmbeddingUnavailable
	}
	if len(texts) == 0 {
		return nil, nil
	}
	if len(texts) > EmbedMaxTexts {
		return nil, fmt.Errorf("ai harness embed: too many texts (%d)", len(texts))
	}
	res, err := c.post(ctx, "/v1/embed", embedBody{Texts: texts}, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrEmbeddingUnavailable, err)
	}
	var out embedResult
	if err := decode(res, &out); err != nil {
		return nil, err
	}
	if len(out.Vectors) != len(texts) {
		return nil, fmt.Errorf("ai harness embed: got %d vectors for %d texts", len(out.Vectors), len(texts))
	}
	return out.Vectors, nil
}

// Embedder trả client mặc định nếu harness đang bật (không gắn với cờ flow nào), ngược lại nil.
func Embedder() *Client {
	_ = ForFlow("") // nạp cấu hình ở lần gọi đầu
	defaultMu.RLock()
	c := defaultClient
	defaultMu.RUnlock()
	if c == nil || !c.cfg.Enabled || c.cfg.URL == "" || c.cfg.Secret == "" {
		return nil
	}
	return c
}
