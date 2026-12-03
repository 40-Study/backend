package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// contestUserRateLimit — giới hạn theo user_id (contract §2.2), đặt SAU auth nên luôn có user_id.
func contestUserRateLimit(rdb *redis.Client, prefix string, max int) fiber.Handler {
	return contestUserRateLimitWindow(rdb, prefix, max, time.Minute)
}

// contestUserRateLimitWindow: như contestUserRateLimit với cửa sổ tuỳ chọn.
func contestUserRateLimitWindow(rdb *redis.Client, prefix string, max int, window time.Duration) fiber.Handler {
	return middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: max, Window: window, KeyPrefix: prefix,
		KeyGenerator: func(c *fiber.Ctx) string {
			id, _ := c.Locals("user_id").(uuid.UUID)
			return id.String()
		},
	})
}

// SetupContestRoutes — MVP "Cuộc thi" (contract §2.2 + ĐÍNH CHÍNH 28/09).
//
// C-02 (review vòng 5, vẫn giữ): KHÔNG dùng group + Use() — Fiber giữ MỘT stack middleware phẳng
// theo TIỀN TỐ nên Use() lan sang mọi route đăng ký sau ở cùng tiền tố (route công khai bị 401).
// Middleware gắn TRỰC TIẾP làm tham số của TỪNG route.
//
// I-04: các route TĨNH (/me, /manage, /manage/quiz-options, /manage/:id, /manage/:id/participants)
// PHẢI đăng ký TRƯỚC "/:slug" — Fiber khớp theo thứ tự đăng ký, không tự ưu tiên segment tĩnh.
//
// Route cũ đã GỠ (lộ đáp án/không có kiểm quyền): POST /:id/publish, GET|POST /:id/problems,
// PUT|DELETE /:id/problems/:problemId, POST /:id/problems/:problemId/submit, GET /:id/submissions/me.
func SetupContestRoutes(api fiber.Router, cfg *config.Config, h *handler.ContestHandler, rdb *redis.Client,
	permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	optional := middleware.OptionalAuth(cfg, rdb)
	manage := permChecker.RequirePermissions("CONTESTS_MANAGE_OWN")
	approve := permChecker.RequirePermissions("CONTESTS_APPROVE_ALL")

	// ── Tĩnh (trước /:slug) ──
	api.Get("/contests", h.ListContests)
	api.Get("/contests/me", auth, h.GetMyContests)
	api.Get("/contests/manage", auth, manage, h.ListManage)
	api.Get("/contests/manage/quiz-options", auth, manage, h.QuizOptions)
	api.Get("/contests/manage/:id", auth, manage, h.GetManage)
	api.Get("/contests/manage/:id/participants", auth, manage, h.ListParticipants)

	// ── Công khai theo slug ──
	api.Get("/contests/:slug", optional, h.GetContest)

	// ── Giảng viên ──
	api.Post("/contests", auth, manage, h.CreateContest)
	api.Put("/contests/:id", auth, manage, h.UpdateContest)
	api.Delete("/contests/:id", auth, manage, h.DeleteContest)
	api.Post("/contests/:id/submit-review", auth, manage, h.SubmitReview)

	// ── Thí sinh ──
	api.Post("/contests/:id/join", auth, contestUserRateLimit(rdb, "rl:contest:join", 20), h.JoinContest)
	api.Post("/contests/:id/start", auth, contestUserRateLimit(rdb, "rl:contest:start", 10), h.StartContest)
	api.Post("/contests/:id/submit", auth, contestUserRateLimit(rdb, "rl:contest:submit", 10), h.SubmitContest)
	// Lưu nháp tự động (client gọi khi đổi đáp án, nên giới hạn rộng hơn submit).
	api.Put("/contests/:id/draft", auth, contestUserRateLimit(rdb, "rl:contest:draft", 60), h.SaveContestDraft)
	api.Get("/contests/:id/my-result", auth, h.MyResult)
	api.Get("/contests/:id/leaderboard", optional, h.Leaderboard)
	api.Get("/contests/:id/certificate", auth, h.Certificate)

	// Judge routes are authenticated and do not expose hidden test inputs/outputs.
	api.Get("/contests/:id/code", auth, h.CodeSession)
	api.Post("/contests/:id/code/start", auth, middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins()), h.StartCode)
	api.Post("/contests/:id/code/run", auth, middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins()), contestUserRateLimit(rdb, "rl:contest:code", 20), h.RunContestCode)
	api.Post("/contests/:id/code/submit", auth, middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins()), contestUserRateLimit(rdb, "rl:contest:code-submit", 10), h.SubmitContestCode)
	api.Post("/contests/:id/code/finish", auth, middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins()), h.FinishCode)

	// ── Admin ──
	api.Get("/admin/contests", auth, approve, h.AdminListContests)
	api.Post("/admin/contests/:id/approve", auth, approve, middleware.Audit(auditRec, model.AuditActionContestApprove, "contest", "id"), h.ApproveContest)
	api.Post("/admin/contests/:id/reject", auth, approve, middleware.Audit(auditRec, model.AuditActionContestReject, "contest", "id"), h.RejectContest)
	api.Post("/admin/contests/:id/cancel", auth, approve, middleware.Audit(auditRec, model.AuditActionContestCancel, "contest", "id"), h.CancelContest)
	api.Put("/admin/contests/:id/prizes", auth, approve, middleware.Audit(auditRec, model.AuditActionContestPrizesUpdate, "contest", "id"), h.UpdatePrizes)
	api.Post("/admin/contests/:id/finalize", auth, approve, middleware.Audit(auditRec, model.AuditActionContestFinalize, "contest", "id"), h.FinalizeContest)
}
