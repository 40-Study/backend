package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

func SetupStudyAssistRoutes(api fiber.Router, cfg *config.Config, rdb *redis.Client, h *handler.StudyAssistHandler) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	origin := middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins())
	api.Post("/study-assist/generate", origin, middleware.MaxBodyBytes(160<<10), auth, aiUserRateLimit(rdb, "rl:study:generate", 3), h.Generate)
	api.Post("/study-assist/transcribe", origin, middleware.MaxBodyBytes(4<<20), auth, aiUserRateLimit(rdb, "rl:study:transcribe", 60), h.Transcribe)
	api.Post("/study-assist/next", origin, auth, aiUserRateLimit(rdb, "rl:study:next", 20), h.Next)
	api.Post("/study-assist/answer", origin, auth, aiUserRateLimit(rdb, "rl:study:answer", 30), h.Answer)
	api.Post("/study-assist/report", origin, auth, aiUserRateLimit(rdb, "rl:study:report", 10), h.Report)
	api.Post("/study-assist/observe", origin, auth, aiUserRateLimit(rdb, "rl:study:observe", 10), h.Observe)
	api.Post("/study-assist/status", origin, auth, aiUserRateLimit(rdb, "rl:study:status", 10), h.Status)
	api.Post("/study-assist/document", origin, middleware.MaxBodyBytes(4<<20), auth, aiUserRateLimit(rdb, "rl:study:document", 30), h.Document)
	api.Post("/study-assist/context", origin, middleware.MaxBodyBytes(256<<10), auth, aiUserRateLimit(rdb, "rl:study:context", 30), h.SaveContext)
	api.Post("/study-assist/ask/stream", origin, middleware.MaxBodyBytes(16<<10), auth, aiUserRateLimit(rdb, "rl:study:ask", 15), h.AskStream)
}

// SetupStudyTranscriptIngestRoute đăng ký cổng nhận bản chép lời của note-taker. Không qua auth/origin của người dùng:
// handler tự xác thực chữ ký HMAC.
func SetupStudyTranscriptIngestRoute(api fiber.Router, h *handler.StudyTranscriptIngestHandler) {
	api.Post("/internal/study-assist/transcript-ingest", middleware.MaxBodyBytes(512<<10), h.Ingest)
}

// SetupStudyAINotesRoutes đăng ký bật/tắt ghi chú AI cả phòng (note-taker). Có auth; quyền điều hành do service kiểm.
func SetupStudyAINotesRoutes(api fiber.Router, cfg *config.Config, rdb *redis.Client, h *handler.StudyAINotesHandler) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	origin := middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins())
	api.Get("/study-assist/rooms/:roomName/ai-notes", auth, aiUserRateLimit(rdb, "rl:study:ainotes-get", 30), h.Get)
	api.Post("/study-assist/rooms/:roomName/ai-notes", origin, middleware.MaxBodyBytes(1<<10), auth, aiUserRateLimit(rdb, "rl:study:ainotes-set", 20), h.Set)
}
