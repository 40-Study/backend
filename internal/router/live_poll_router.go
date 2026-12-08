package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupLivePollRoutes: câu hỏi nhanh trong buổi live. Middleware gắn trực tiếp vào từng route (không dùng Group.Use)
// để không lan sang các route khác cùng tiền tố /livestream.
func SetupLivePollRoutes(api fiber.Router, cfg *config.Config, h *handler.LivePollHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	writeLimit := contestUserRateLimitWindow(rdb, "rl:live-poll:write", 30, time.Minute)
	// Bầu lại được nên nới hơn: đổi ý vài lần là bình thường, spam nút thì bị chặn.
	voteLimit := contestUserRateLimitWindow(rdb, "rl:live-poll:vote", 30, time.Minute)

	api.Get("/livestream/:id/polls", auth, h.List)
	api.Post("/livestream/:id/polls", auth, writeLimit, h.Create)
	api.Get("/livestream/:id/polls/:pollId/results", auth, h.Results)
	api.Post("/livestream/:id/polls/:pollId/vote", auth, voteLimit, h.Vote)
	api.Post("/livestream/:id/polls/:pollId/close", auth, writeLimit, h.Close)
	api.Post("/livestream/:id/polls/:pollId/reveal", auth, writeLimit, h.Reveal)
	api.Post("/livestream/:id/polls/:pollId/correct", auth, writeLimit, h.SetCorrect)
}
