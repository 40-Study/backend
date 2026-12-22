package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

func SetupLivestreamRoutes(api fiber.Router, cfg *config.Config, h *handler.LivestreamHandler, redis *redis.Client) {
	live := api.Group("/livestream")
	live.Use(middleware.AuthMiddleware(cfg, redis))
	live.Post("/", h.Create)
	live.Get("/", h.GetAll)
	live.Get("/:id", h.GetByID)
	live.Put("/:id", h.Update)
	live.Delete("/:id", h.Delete)
	live.Post("/:id/start", h.Start)
	live.Post("/:id/end", h.End)
	live.Post("/:id/join", h.Join)
	live.Post("/:id/leave", h.Leave)
	live.Get("/:id/participants", h.GetParticipants)
	live.Post("/:id/mute", h.MuteParticipant)
	live.Post("/:id/kick", h.KickParticipant)
	live.Post("/:id/lock-whiteboard", h.LockWhiteboard)
	live.Post("/:id/unlock-whiteboard", h.UnlockWhiteboard)
	live.Post("/:id/screenshare/start", h.StartScreenShare)
	live.Post("/:id/screenshare/stop", h.StopScreenShare)
	live.Post("/:id/screenshare/enable", h.EnableStudentScreenShare)
	live.Post("/:id/screenshare/disable", h.DisableStudentScreenShare)
}

func SetupChatRoutes(api fiber.Router, cfg *config.Config, h *handler.ChatHandler, redis *redis.Client) {
	chat := api.Group("/chat")
	chat.Use(middleware.AuthMiddleware(cfg, redis))
	chat.Post("/send", h.Send)
	chat.Get("/:sessionId/messages", h.GetMessages)
	chat.Delete("/:id", h.DeleteMessage)
	chat.Post("/:id/pin", h.PinMessage)
	chat.Post("/:id/unpin", h.UnPinMessage)
}

func SetupWhiteboardRoutes(api fiber.Router, cfg *config.Config, h *handler.WhiteboardHandler, redis *redis.Client) {
	whiteboard := api.Group("/whiteboard")
	whiteboard.Use(middleware.AuthMiddleware(cfg, redis))
	whiteboard.Get("/:sessionId/snapshot", h.GetSnapshot)
	whiteboard.Post("/:sessionId/snapshot", h.SaveSnapshot)
	whiteboard.Post("/:sessionId/event", h.BroadcastEvent)
}

func SetupAnalyticsRoutes(api fiber.Router, cfg *config.Config, h *handler.AnalyticsHandler, redis *redis.Client) {
	analytics := api.Group("/analytics")
	analytics.Use(middleware.AuthMiddleware(cfg, redis))
	analytics.Get("/livestream/:sessionId", h.GetLivestreamAnalytics)
	analytics.Get("/assignment/:assignmentId", h.GetAssignmentAnalytics)
	analytics.Get("/participants/:sessionId", h.GetParticipantAnalytics)
}

func SetupAssignmentRoutes(api fiber.Router, cfg *config.Config, h *handler.AssignmentHandler, redis *redis.Client) {
	assignments := api.Group("/assignments")
	assignments.Use(middleware.AuthMiddleware(cfg, redis))

	assignments.Post("/", h.Create)
	assignments.Get("/", h.GetBySession)
	assignments.Get("/:id", h.GetByID)
	assignments.Get("/:id/sandbox", h.GetSandbox)
	assignments.Put("/:id", h.Update)
	assignments.Delete("/:id", h.Delete)
	assignments.Post("/:id/publish", h.Publish)
	assignments.Post("/:id/unpublish", h.Unpublish)
	assignments.Get("/:id/testcases", h.GetTestCases)
	assignments.Post("/:id/testcases", h.AddTestCase)

	// R4: bài tập theo lớp (quyền xem lớp xét trong service, không phải ở middleware).
	api.Get("/classes/:classId/assignments", middleware.AuthMiddleware(cfg, redis), h.GetByClass)
	// QA7-S7-09 (C16): bài tập của chính học viên, một request thay cho fan-out theo phiên.
	api.Get("/me/assignments", middleware.AuthMiddleware(cfg, redis), h.GetMine)
	assignments.Post("/:id/testcases/import", h.ImportTestCases)
	assignments.Put("/:id/testcases/:tcId", h.UpdateTestCase)
	assignments.Delete("/:id/testcases/:tcId", h.DeleteTestCase)
}

func SetupSubmissionRoutes(api fiber.Router, cfg *config.Config, h *handler.SubmissionHandler, redis *redis.Client) {
	submissions := api.Group("/submissions")
	submissions.Use(middleware.AuthMiddleware(cfg, redis))
	// Mỗi lần nộp/chạy đẩy job vào Judge0 dùng chung: giới hạn theo người dùng như bài học và cuộc thi.
	submissions.Post("/", contestUserRateLimit(redis, "rl:assignment:submit", 10), h.Submit)
	submissions.Post("/run", contestUserRateLimit(redis, "rl:assignment:run", 20), h.RunCode)
	submissions.Post("/run-custom", contestUserRateLimit(redis, "rl:assignment:run", 20), h.RunCustomCode)
	submissions.Post("/execute", middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins()), contestUserRateLimit(redis, "rl:code:execute", 20), h.ExecuteCode) // Free sandbox - no assignment required
	submissions.Get("/:id", h.GetByID)
	submissions.Get("/assignment/:assignmentId", h.GetByAssignment)
	submissions.Get("/my/:assignmentId", h.GetMySubmissions)
	submissions.Get("/user/:userId", h.GetByUser)
}

// SetupLiveAssignmentDraftRoutes: giảng viên giao bản nháp bài tập AI soạn trong phòng live (thẻ "Giao ngay").
func SetupLiveAssignmentDraftRoutes(api fiber.Router, cfg *config.Config, h *handler.LiveAssignmentDraftHandler, redis *redis.Client) {
	api.Post("/assignments/ai-drafts/:id/publish", middleware.AuthMiddleware(cfg, redis), h.Publish)
}
