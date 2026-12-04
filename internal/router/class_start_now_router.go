package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupClassStartNowRoutes: POST /api/classes/:classId/sessions/start-now. Đăng ký riêng như các route cùng lane; không trùng
// route nào của nhóm /classes/:classId/sessions vì nhóm đó không có POST /:id.
func SetupClassStartNowRoutes(api fiber.Router, cfg *config.Config, h *handler.ClassStartNowHandler, rdb *redis.Client) {
	api.Post("/classes/:classId/sessions/start-now", middleware.AuthMiddleware(cfg, rdb), h.StartNow)
}
