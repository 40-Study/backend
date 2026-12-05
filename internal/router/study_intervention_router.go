package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

func SetupStudyInterventionRoutes(api fiber.Router, cfg *config.Config, rdb *redis.Client, h *handler.StudyInterventionHandler) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	origin := middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins())
	api.Post("/study-assist/intervention/trigger", origin, middleware.MaxBodyBytes(8<<10), auth, aiUserRateLimit(rdb, "rl:study:intervention-trigger", 10), h.Trigger)
	api.Post("/study-assist/intervention/submit", origin, middleware.MaxBodyBytes(16<<10), auth, aiUserRateLimit(rdb, "rl:study:intervention-submit", 20), h.Submit)
	api.Get("/study-assist/session-analytics", auth, aiUserRateLimit(rdb, "rl:study:session-analytics", 30), h.Analytics)
}
