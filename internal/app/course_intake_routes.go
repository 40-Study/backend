package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
)

// registerCourseIntakeRoutes: đăng ký nhận thông báo khai giảng của khoá học theo lớp (contract course-delivery-mode, Backend 3).
func registerCourseIntakeRoutes(fiberApp *fiber.App, res *Resources, services *Services) {
	router.SetupCourseIntakeRoutes(fiberApp.Group("/api"), res.Config, handler.NewCourseIntakeHandler(services.CourseIntake), res.Redis)
}
