package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// SetupMessageAttachmentRoutes: tải tệp đính kèm tin nhắn (đăng ký riêng ở app/message_attachment_routes.go). Hạn mức
// theo user_id (route sau auth): perMinute lần tải mỗi phút (MESSAGE_UPLOAD_PER_MINUTE); vượt thì 429
// ATTACHMENT_RATE_LIMITED kèm retry_after. Hạn mức số tệp chờ gửi/byte mỗi 24 giờ nằm ở service.
func SetupMessageAttachmentRoutes(api fiber.Router, cfg *config.Config, h *handler.MessageAttachmentHandler, redis *redis.Client, perMinute int) {
	if perMinute <= 0 {
		perMinute = config.DefaultMessageUploadPerMinute
	}
	limit := middleware.RateLimiter(redis, middleware.RateLimitConfig{
		Max: perMinute, Window: time.Minute, KeyPrefix: "rl:attachments:upload",
		KeyGenerator: func(c *fiber.Ctx) string {
			id, _ := c.Locals("user_id").(uuid.UUID)
			return id.String()
		},
		OnLimited: func(c *fiber.Ctx, retryAfter int) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"code":        service.MessageUploadRateLimitedCode,
				"message":     "Bạn tải tệp lên quá nhanh, vui lòng thử lại sau ít phút.",
				"retry_after": retryAfter,
			})
		},
	})
	auth := middleware.AuthMiddleware(cfg, redis)
	api.Post("/attachments/upload", auth, limit, h.Upload)
	// Gỡ tệp chưa gửi: trả lại một chỗ trong hạn mức tệp chờ gửi (byte 24 giờ vẫn tính).
	api.Delete("/attachments/:uploadId", auth, h.DeletePending)
}
