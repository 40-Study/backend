package aiharness

import (
	"crypto/hmac"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"
)

// SignatureMaxSkew: lệch đồng hồ tối đa giữa harness và backend (khớp ai_harness/security/signing.py).
const SignatureMaxSkew = 300 * time.Second

// ErrSignature: request nội bộ từ harness không có chữ ký hợp lệ.
var ErrSignature = errors.New("invalid harness signature")

// VerifySignature kiểm chữ ký HMAC của một request harness -> backend, cùng scheme với Sign:
// "<unix_ts>.<sha256_hex(body)>" ký bằng AI_HARNESS_SHARED_SECRET. Bí mật trống, thiếu header, timestamp hỏng hoặc
// lệch quá SignatureMaxSkew, chữ ký sai: đều trả ErrSignature (không phân biệt lý do với người gọi).
func VerifySignature(secret string, body []byte, timestamp, signature string, now time.Time) error {
	timestamp, signature = strings.TrimSpace(timestamp), strings.TrimSpace(signature)
	if secret == "" || timestamp == "" || signature == "" {
		return ErrSignature
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrSignature
	}
	if math.Abs(float64(now.UnixNano())/1e9-float64(ts)) > SignatureMaxSkew.Seconds() {
		return ErrSignature
	}
	_, expected := Sign(secret, body, time.Unix(ts, 0))
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return ErrSignature
	}
	return nil
}

// Secret trả bí mật dùng chung của client (để cấp actor token cho đúng harness đang gọi).
func (c *Client) Secret() string {
	if c == nil {
		return ""
	}
	return c.cfg.Secret
}
