package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupTeacherAnalyticsOverviewRoutes: GET /api/teacher/analytics/overview. Chỉ vai TEACHER đang hoạt động
// (requireActiveTeacher); số liệu luôn là của người gọi.
func SetupTeacherAnalyticsOverviewRoutes(api fiber.Router, cfg *config.Config, h *handler.TeacherAnalyticsOverviewHandler, rdb *redis.Client) {
	api.Get("/teacher/analytics/overview", middleware.AuthMiddleware(cfg, rdb), requireActiveTeacher, h.Overview)
}
