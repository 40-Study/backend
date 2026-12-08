package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLivePollRoutes: câu hỏi nhanh / kiểm tra mức hiểu bài trong buổi live (/livestream/:id/polls). Tự dựng service
// ở đây (cùng lý do registerLiveGameRoutes) để không sửa Repositories/Services/Handlers mà các lane khác đang đụng.
func registerLivePollRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services) {
	svc := service.NewLivePollService(repository.NewLivePollRepository(res.DB), services.Livestream, repos.Livestream, services.Livekit)
	services.Livestream.SetSessionPollCloser(svc.CloseAllForSession) // phiên kết thúc thì đóng các câu còn mở
	router.SetupLivePollRoutes(fiberApp.Group("/api"), res.Config, handler.NewLivePollHandler(svc), res.Redis)
}
