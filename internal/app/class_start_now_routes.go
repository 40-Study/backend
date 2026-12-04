package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerClassStartNowRoutes: "Dạy ngay" (POST /api/classes/:classId/sessions/start-now), cần job phòng buổi học dựng ở app.go.
func registerClassStartNowRoutes(fiberApp *fiber.App, res *Resources, svc *service.ClassStartNowService, permChecker *middleware.PermissionChecker) {
	router.SetupClassStartNowRoutes(fiberApp.Group("/api"), res.Config, handler.NewClassStartNowHandler(svc, permChecker), res.Redis)
}
