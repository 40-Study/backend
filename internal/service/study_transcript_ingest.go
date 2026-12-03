package service

// Cổng nhận bản chép lời có người nói từ note-taker (AI/livekit_notetaker). Xác thực HMAC khớp từng byte với
// AI/ai_harness/security/signing.py: ký "<unix_ts>.<sha256_hex(body)>" bằng AI_HARNESS_SHARED_SECRET, header
// X-Harness-Timestamp + X-Harness-Signature, lệch đồng hồ tối đa 300 s.

import (
	"context"
	"crypto/hmac"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/aiharness"
)

const harnessSignatureMaxSkew = 300 * time.Second

var ErrHarnessSignature = errors.New("invalid harness signature")

// VerifyHarnessSignature: secret trống, thiếu header, timestamp hỏng/quá hạn hoặc chữ ký sai đều trả ErrHarnessSignature.
func VerifyHarnessSignature(secret string, body []byte, timestamp, signature string, now time.Time) error {
	timestamp, signature = strings.TrimSpace(timestamp), strings.TrimSpace(signature)
	if secret == "" || timestamp == "" || signature == "" {
		return ErrHarnessSignature
	}
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrHarnessSignature
	}
	if math.Abs(float64(now.UnixNano())/1e9-float64(ts)) > harnessSignatureMaxSkew.Seconds() {
		return ErrHarnessSignature
	}
	_, expected := aiharness.Sign(secret, body, time.Unix(ts, 0))
	if !hmac.Equal([]byte(expected), []byte(signature)) {
		return ErrHarnessSignature
	}
	return nil
}

// IngestTranscript nối các đoạn (có người nói) vào ngữ cảnh buổi live, khử trùng theo (speaker_id, start, end), rồi
// kích hoạt kiểm tra chương. Trả số đoạn mới thực sự được thêm.
func (s *StudyAssistService) IngestTranscript(ctx context.Context, sessionID string, segments []StudySegment) (int, error) {
	id, err := uuid.Parse(sessionID)
	if err != nil {
		return 0, aiInvalid("Mã phòng học không hợp lệ.")
	}
	if len(segments) == 0 {
		return 0, aiInvalid("Cần ít nhất một đoạn bản chép lời.")
	}
	scope := StudyScope{SessionID: id.String()}
	key, err := StudyScopeKey(scope, uuid.Nil)
	if err != nil {
		return 0, err
	}
	_, added, err := s.saveContext(ctx, key, StudyContextUpdate{StudyScope: scope, Segments: segments, Append: true})
	return added, err
}
