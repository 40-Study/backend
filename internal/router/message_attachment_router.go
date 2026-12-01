package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupMessageAttachmentRoutes: tải tệp đính kèm tin nhắn (đăng ký riêng ở app/message_attachment_routes.go).
func SetupMessageAttachmentRoutes(api fiber.Router, cfg *config.Config, h *handler.MessageAttachmentHandler, redis *redis.Client) {
	api.Post("/attachments/upload", middleware.AuthMiddleware(cfg, redis), h.Upload)
}
