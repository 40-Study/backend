package router

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupAIPlatformToolRoutes: cổng nội bộ harness -> backend. KHÔNG gắn AuthMiddleware (harness không có JWT người dùng);
// handler tự xác thực bằng chữ ký HMAC + actor token. Giới hạn thân request vì tham số tool luôn nhỏ.
func SetupAIPlatformToolRoutes(api fiber.Router, h *handler.AIPlatformToolHandler) {
	api.Post("/internal/ai-tools/:tool", middleware.MaxBodyBytes(64<<10), h.Call)
}
