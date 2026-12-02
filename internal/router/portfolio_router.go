package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

func SetupPortfolioRoutes(api fiber.Router, cfg *config.Config, rdb *redis.Client, h *handler.PortfolioHandler) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	origin := middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins())
	api.Get("/portfolio/me", auth, h.GetMe)
	api.Post("/portfolio/chat", origin, middleware.MaxBodyBytes(128<<10), auth, aiUserRateLimit(rdb, "rl:portfolio:chat", 10), h.Chat)
	api.Put("/portfolio/me", origin, middleware.MaxBodyBytes(128<<10), auth, aiUserRateLimit(rdb, "rl:portfolio:save", 20), h.SaveMe)
}
