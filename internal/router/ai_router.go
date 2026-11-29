package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// aiUserRateLimit: hạn mức theo user_id (route đứng sau auth nên luôn có user_id). Model AI chạy CPU, mỗi lời gọi
// tốn vài giây tới vài chục giây, nên hạn mức chặn một tài khoản chiếm hết service.
func aiUserRateLimit(rdb *redis.Client, prefix string, max int) fiber.Handler {
	return middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: max, Window: time.Minute, KeyPrefix: prefix,
		KeyGenerator: func(c *fiber.Ctx) string {
			id, _ := c.Locals("user_id").(uuid.UUID)
			return id.String()
		},
		Message: "Bạn gửi yêu cầu AI quá nhanh, vui lòng thử lại sau ít phút.",
	})
}

// SetupAIRoutes (lane BE-AI, contract C2): đăng ký riêng ở app/ai_routes.go như wishlist/attachments. Middleware
// gắn TRỰC TIẾP vào từng route (không group.Use) để không lan sang route khác cùng tiền tố /api.
func SetupAIRoutes(api fiber.Router, cfg *config.Config, h *handler.AIHandler, rdb *redis.Client, permChecker *middleware.PermissionChecker) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	api.Get("/ai/health", auth, h.Health)
	api.Post("/ai/chat", auth, aiUserRateLimit(rdb, "rl:ai:chat", 20), h.Chat)
	api.Post("/ai/chat/stream", auth, aiUserRateLimit(rdb, "rl:ai:chat", 20), h.ChatStream)
	api.Post("/ai/code-hint", auth, aiUserRateLimit(rdb, "rl:ai:hint", 10), h.CodeHint)
	api.Post("/ai/quiz/generate", auth, permChecker.RequirePermissions("COURSES_CREATE"), aiUserRateLimit(rdb, "rl:ai:quiz", 5), h.GenerateQuiz)
}
