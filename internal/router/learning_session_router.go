package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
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
	api.Post("/learning-sessions", sameOrigin, auth, h.Create)
	api.Post("/learning-sessions/:id/events", sameOrigin, auth, h.AddEvents)
	api.Post("/learning-sessions/:id/end", sameOrigin, auth, h.End)

	// Cùng tiền tố /parent/children/:id với parent_dashboard_router.go; liên kết PH–con kiểm ở service (403 ERR_CHILD_NOT_LINKED).
	api.Get("/parent/children/:id/focus", auth, h.ChildFocus)
	api.Get("/parent/children/:id/ai-report", auth, h.ChildAIReport)

	api.Get("/teacher/courses/:courseId/rewind-heatmap", auth, h.RewindHeatmap)
	api.Get("/quizzes/:id/question-stats", auth, quizStats.GetQuestionStats)
}
