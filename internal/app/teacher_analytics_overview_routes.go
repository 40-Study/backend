package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerTeacherAnalyticsOverviewRoutes: trang Thống kê tổng quan của giảng viên (GET /teacher/analytics/overview).
func registerTeacherAnalyticsOverviewRoutes(fiberApp *fiber.App, res *Resources) {
	svc := service.NewTeacherAnalyticsOverviewService(repository.NewTeacherAnalyticsOverviewRepository(res.DB))
	router.SetupTeacherAnalyticsOverviewRoutes(fiberApp.Group("/api"), res.Config, handler.NewTeacherAnalyticsOverviewHandler(svc), res.Redis)
}
