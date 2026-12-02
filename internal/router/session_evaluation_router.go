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

// SetupSessionEvaluationRoutes đăng ký các route đánh giá hiệu suất buổi học bằng AI (UC-G8)
// cho cả phụ huynh (xem/nhắn khích lệ/chạy lại AI) lẫn học sinh (xem lịch sử, kích hoạt sau video/live).
func SetupSessionEvaluationRoutes(api fiber.Router, cfg *config.Config, h *handler.SessionEvaluationHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	evalLimit := middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: 15, Window: time.Minute, KeyPrefix: "rate:session-eval-trigger",
		KeyGenerator: func(c *fiber.Ctx) string {
			if id, ok := c.Locals("user_id").(uuid.UUID); ok {
				return id.String()
			}
			return "anon"
		},
		OnLimited: func(c *fiber.Ctx, retryAfter int) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"code":        "RATE_LIMITED",
				"message":     "Bạn yêu cầu đánh giá AI quá nhanh, vui lòng thử lại sau ít giây.",
				"retry_after": retryAfter,
			})
		},
	})

	// Phụ huynh
	api.Get("/parent/children/:id/session-evaluations", auth, h.ListForParent)
	api.Get("/parent/children/:id/session-evaluations/:evalId", auth, h.GetForParent)
	api.Post("/parent/children/:id/session-evaluations/:evalId/note", auth, h.SaveParentNote)
	api.Post("/parent/children/:id/session-evaluations/:evalId/regenerate", auth, evalLimit, h.RegenerateForParent)

	// Học sinh & kích hoạt thủ công / đồng bộ sau phiên học
	api.Get("/me/session-evaluations", auth, h.ListForStudent)
	api.Get("/me/session-evaluations/:evalId", auth, h.GetForStudent)
	api.Post("/learning-sessions/:id/evaluate", auth, evalLimit, h.EvaluateVideoSession)
	api.Post("/livestreams/:id/evaluate", auth, evalLimit, h.EvaluateLiveSession)
}
