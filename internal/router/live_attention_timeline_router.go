package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupLiveAttentionTimelineRoutes: biểu đồ nhịp lớp theo ô 30 giây của buổi live. Middleware gắn trực tiếp vào route
// (không dùng Group.Use) để không lan sang các route khác cùng tiền tố /livestream.
func SetupLiveAttentionTimelineRoutes(api fiber.Router, cfg *config.Config, h *handler.LiveAttentionTimelineHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	readLimit := contestUserRateLimitWindow(rdb, "rl:live-attention-timeline", 30, time.Minute)
	api.Get("/livestream/:id/attention-timeline", auth, readLimit, h.Get)
}
