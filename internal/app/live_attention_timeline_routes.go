package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLiveAttentionTimelineRoutes: biểu đồ nhịp lớp của buổi live (/livestream/:id/attention-timeline). Tự dựng service
// ở đây (cùng lý do registerLivePollRoutes) để không sửa Repositories/Services/Handlers mà các lane khác đang đụng.
func registerLiveAttentionTimelineRoutes(fiberApp *fiber.App, res *Resources, services *Services) {
	svc := service.NewLiveAttentionTimelineService(res.DB, services.Livestream)
	router.SetupLiveAttentionTimelineRoutes(fiberApp.Group("/api"), res.Config, handler.NewLiveAttentionTimelineHandler(svc), res.Redis)
}
