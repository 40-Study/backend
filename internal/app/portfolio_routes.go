package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

func registerPortfolioRoutes(fiberApp *fiber.App, res *Resources) {
	svc := service.NewPortfolioService(res.DB, res.Config)
	h := handler.NewPortfolioHandler(svc)
	router.SetupPortfolioRoutes(fiberApp.Group("/api"), res.Config, res.Redis, h)
}
