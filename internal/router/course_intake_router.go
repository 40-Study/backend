package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupCourseIntakeRoutes: GET/POST/DELETE /courses/:course_id/intake-subscription, bắt buộc đăng nhập (đăng ký nhận thông báo
// khi khoá học theo lớp mở lớp). Đứng riêng như route open-classes vì nhóm /courses ở SetupCourseRoutes đã đóng.
func SetupCourseIntakeRoutes(api fiber.Router, cfg *config.Config, h *handler.CourseIntakeHandler, redis *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, redis)
	api.Get("/courses/:course_id/intake-subscription", auth, h.GetStatus)
	api.Post("/courses/:course_id/intake-subscription", auth, h.Subscribe)
	api.Delete("/courses/:course_id/intake-subscription", auth, h.Unsubscribe)
}
