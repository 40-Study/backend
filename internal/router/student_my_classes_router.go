package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupStudentMyClassesRoutes: GET /me/classes (bắt buộc đăng nhập) — mọi lớp học viên đang học, kể cả lớp không gắn khoá.
func SetupStudentMyClassesRoutes(api fiber.Router, cfg *config.Config, h *handler.StudentMyClassesHandler, redis *redis.Client) {
	api.Get("/me/classes", middleware.AuthMiddleware(cfg, redis), h.GetMyClasses)
}
