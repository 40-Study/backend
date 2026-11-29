package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupLessonAttachmentRoutes (Discord #9): đăng ký riêng ở app.go (như wishlist/withdrawal) thay vì thêm
// tham số vào SetupCourseRoutes/SetupAllRoutes dùng chung nhiều lane. Mọi route cần đăng nhập; quyền
// theo bài/khoá kiểm ở service.
func SetupLessonAttachmentRoutes(api fiber.Router, cfg *config.Config, h *handler.LessonAttachmentHandler, redis *redis.Client) {
	attachments := api.Group("/lessons/:lessonId/attachments", middleware.AuthMiddleware(cfg, redis))
	attachments.Get("/", h.List)
	attachments.Post("/", h.Upload)
	attachments.Delete("/:attachmentId", h.Delete)
}
