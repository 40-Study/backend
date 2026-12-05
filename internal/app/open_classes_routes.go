package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
)

// registerOpenClassesRoutes: lớp đang mở của khoá cho học viên chọn lớp trước khi mua (contract class-selection, Backend 1).
func registerOpenClassesRoutes(fiberApp *fiber.App, res *Resources, services *Services) {
	router.SetupOpenClassesRoutes(fiberApp.Group("/api"), res.Config, handler.NewOpenClassesHandler(services.ClassSelection), res.Redis)
	// Lớp của học viên (mọi lớp, kể cả lớp không gắn khoá) cho trang "Lớp của tôi".
	router.SetupStudentMyClassesRoutes(fiberApp.Group("/api"), res.Config, handler.NewStudentMyClassesHandler(services.ClassSelection), res.Redis)
}
