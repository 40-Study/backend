package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgWalletRoutes (ORG-3.1): ví doanh thu của tổ chức (chỉ đọc).
func registerOrgWalletRoutes(fiberApp *fiber.App, res *Resources, pc *middleware.PermissionChecker) {
	svc := service.NewOrgWalletService(repository.NewOrgWalletRepository(res.DB))
	router.SetupOrgWalletRoutes(fiberApp.Group("/api"), res.Config, handler.NewOrgWalletHandler(svc), res.Redis, pc)
}
