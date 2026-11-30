package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupOpenClassesRoutes: GET /courses/:course_id/open-classes (+ GET /courses/:course_id/my-class, bắt buộc đăng nhập), CÔNG KHAI với đăng nhập tuỳ chọn (nhóm /courses/:course_id/classes
// bên SetupCourseRoutes bắt buộc đăng nhập nên route này đứng riêng, đăng ký ở app như các route thêm sau).
func SetupOpenClassesRoutes(api fiber.Router, cfg *config.Config, h *handler.OpenClassesHandler, redis *redis.Client) {
	api.Get("/courses/:course_id/open-classes", middleware.OptionalAuth(cfg, redis), h.GetOpenClasses)
	// Lớp của tôi trong khoá: cần đăng nhập (khách không có lớp để trả).
	api.Get("/courses/:course_id/my-class", middleware.AuthMiddleware(cfg, redis), h.GetMyClass)
}
