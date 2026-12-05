package handler

import (
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/service"
)

// StudyTranscriptIngestHandler nhận bản chép lời có người nói từ note-taker. Không có xác thực người dùng: chỉ chữ ký HMAC
// (cùng bí mật AI_HARNESS_SHARED_SECRET với harness) mới cho qua; thiếu bí mật thì mọi request đều bị từ chối.
type StudyTranscriptIngestHandler struct {
	svc    *service.StudyAssistService
	secret func() string
}

func NewStudyTranscriptIngestHandler(s *service.StudyAssistService) *StudyTranscriptIngestHandler {
	return &StudyTranscriptIngestHandler{svc: s, secret: func() string { return aiharness.ConfigFromEnv().Secret }}
}

// WithSecret thay nguồn bí mật (test).
func (h *StudyTranscriptIngestHandler) WithSecret(secret func() string) *StudyTranscriptIngestHandler {
	h.secret = secret
	return h
}

// Ingest handles POST /api/internal/study-assist/transcript-ingest.
func (h *StudyTranscriptIngestHandler) Ingest(c *fiber.Ctx) error {
	body := c.BodyRaw() // đúng byte đã ký, không giải nén/biến đổi
	if err := service.VerifyHarnessSignature(h.secret(), body, c.Get("X-Harness-Timestamp"), c.Get("X-Harness-Signature"), time.Now()); err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "unauthorized"})
	}
	var in struct {
		SessionID string                 `json:"session_id"`
		Segments  []service.StudySegment `json:"segments"`
	}
	if json.Unmarshal(body, &in) != nil {
		return aiBadBody(c)
	}
	accepted, err := h.svc.IngestTranscript(c.Context(), in.SessionID, in.Segments)
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(fiber.Map{"accepted": accepted})
}
