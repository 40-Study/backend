package handler

import (
	"encoding/json"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/service"
)

// AIPlatformToolHandler: cổng nội bộ để AI harness gọi tool nền tảng. Không có phiên đăng nhập: request phải có chữ ký
// HMAC của harness (cùng bí mật AI_HARNESS_SHARED_SECRET) VÀ actor token do backend cấp khi mở run. Thiếu bí mật thì
// mọi request đều bị từ chối.
type AIPlatformToolHandler struct {
	svc    *service.AIPlatformToolService
	secret func() string
	now    func() time.Time
}

func NewAIPlatformToolHandler(svc *service.AIPlatformToolService) *AIPlatformToolHandler {
	return &AIPlatformToolHandler{svc: svc, secret: func() string { return aiharness.ConfigFromEnv().Secret }, now: time.Now}
}

// WithSecret thay nguồn bí mật (test).
func (h *AIPlatformToolHandler) WithSecret(secret func() string) *AIPlatformToolHandler {
	h.secret = secret
	return h
}

func aiToolUnauthorized(c *fiber.Ctx) error {
	return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "unauthorized"})
}

// Call handles POST /api/internal/ai-tools/:tool, body {"tool": "<tên tool>", "actor": "<token>", "args": {...}}.
// Chữ ký chỉ phủ thân request, nên tên tool phải nằm TRONG thân và trùng với :tool trên đường dẫn: một request đã ký
// cho tool này không phát lại được sang tool khác.
// 401: chữ ký hoặc actor token sai/hết hạn, hoặc body.tool thiếu/khác đường dẫn. 404: tool không có trong hợp đồng. Còn lại luôn 200 với
// {"ok":true,"data":...} hoặc {"ok":false,"error":{"code","message"}}.
func (h *AIPlatformToolHandler) Call(c *fiber.Ctx) error {
	body := c.BodyRaw() // đúng byte đã ký, không giải nén/biến đổi
	secret := h.secret()
	if err := aiharness.VerifySignature(secret, body, c.Get("X-Harness-Timestamp"), c.Get("X-Harness-Signature"), h.now()); err != nil {
		return aiToolUnauthorized(c)
	}
	var in struct {
		Tool  string          `json:"tool"`
		Actor string          `json:"actor"`
		Args  json.RawMessage `json:"args"`
	}
	if json.Unmarshal(body, &in) != nil {
		return aiToolUnauthorized(c) // không đọc được actor token
	}
	actor, err := service.VerifyAIActorToken(secret, in.Actor, h.now())
	if err != nil {
		return aiToolUnauthorized(c)
	}
	tool := c.Params("tool")
	if in.Tool == "" || in.Tool != tool {
		return aiToolUnauthorized(c)
	}
	if !service.HasAIPlatformTool(tool) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": "ERR_NOT_FOUND", "message": "tool not found"})
	}
	return c.JSON(h.svc.Call(c.Context(), actor, tool, in.Args))
}
