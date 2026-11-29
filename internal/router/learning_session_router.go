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

// Giới hạn của route learning sessions (export để test route dùng đúng số).
const (
	LearningSessionCreatePerMinute = 30
	LearningEventsMaxBodyBytes     = 64 << 10
)

// SetupLearningSessionRoutes (contract C1, lane BE-TRACK). Đăng ký riêng (app/learning_session_routes.go) thay vì thêm tham số
// vào SetupAllRoutes vì router dùng chung nhiều lane đang sửa song song.
func SetupLearningSessionRoutes(api fiber.Router, cfg *config.Config, h *handler.LearningSessionHandler,
	quizStats *handler.QuizQuestionStatsHandler, redis *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, redis)

	// events + end nhận navigator.sendBeacon (Content-Type text/plain = simple request, không preflight nên CORS không chặn
	// được): SameOriginRequired đứng TRƯỚC auth như beacon POST /api/progress (MED-3, review 260915) để chặn CSRF bằng cookie.
	// Client dùng Bearer (mobile) không bị ảnh hưởng — xem same_origin_middleware.go.
	sameOrigin := middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins())
	// Tạo phiên: tối đa 30 lần/phút mỗi user (fix/learning-sessions-hardening). Web mở 1 phiên mỗi lần vào bài; 30/phút
	// rộng cho người bấm qua lại giữa các bài nhưng chặn client lỗi tạo phiên trong vòng lặp. Khoá theo user (sau auth).
	createLimit := middleware.RateLimiter(redis, middleware.RateLimitConfig{
		Max: LearningSessionCreatePerMinute, Window: time.Minute, KeyPrefix: "rate:learning-session-create",
		KeyGenerator: func(c *fiber.Ctx) string {
			if id, ok := c.Locals("user_id").(uuid.UUID); ok {
				return id.String()
			}
			return "anon"
		},
		OnLimited: func(c *fiber.Ctx, retryAfter int) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{"code": "RATE_LIMITED",
				"message": "Bạn mở phiên học quá nhanh, vui lòng thử lại sau ít giây.", "retry_after": retryAfter})
		},
	})
	api.Post("/learning-sessions", sameOrigin, auth, createLimit, h.Create)
	// Lô 200 sự kiện ~ 30 KB; 64 KB dư gấp đôi. Đứng trước auth: body quá lớn bị từ chối mà không tốn tra token/Redis.
	api.Post("/learning-sessions/:id/events", sameOrigin, middleware.MaxBodyBytes(LearningEventsMaxBodyBytes), auth, h.AddEvents)
	api.Post("/learning-sessions/:id/end", sameOrigin, auth, h.End)

	// Cùng tiền tố /parent/children/:id với parent_dashboard_router.go; liên kết PH–con kiểm ở service (403 ERR_CHILD_NOT_LINKED).
	api.Get("/parent/children/:id/focus", auth, h.ChildFocus)
	api.Get("/parent/children/:id/ai-report", auth, h.ChildAIReport)

	api.Get("/teacher/courses/:courseId/rewind-heatmap", auth, h.RewindHeatmap)
	api.Get("/quizzes/:id/question-stats", auth, quizStats.GetQuestionStats)
}
