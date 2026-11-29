package app

import (
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	grpcclient "study.com/v1/internal/grpc"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerAIRoutes (lane BE-AI, contract C2): dựng client gRPC + service + handler ngay ở đây (như
// registerLessonAttachmentRoutes) để không phải sửa Resources/Services/Handlers dùng chung nhiều lane.
//
// AI_SERVICE_ADDR rỗng hoặc sai cú pháp -> backend AI nil: server vẫn chạy, /api/ai/health báo healthy:false, các
// route còn lại 503 ai_unavailable. Client gRPC kết nối lười nên AI tắt lúc boot cũng không chặn khởi động.
//
// Trả hàm đóng client (App.Run gọi khi server dừng); không có client thì hàm rỗng.
func registerAIRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker) func() {
	var backend service.AIBackend
	closeAI := func() {}
	if addr := strings.TrimSpace(res.Config.AIServiceAddr); addr != "" {
		client, err := grpcclient.NewAIClient(addr)
		if err != nil {
			log.Printf("[AI] không tạo được client tới %s, các route AI sẽ trả 503: %v", addr, err)
		} else {
			backend = client
			closeAI = func() {
				if err := client.Close(); err != nil {
					log.Printf("[AI] đóng client gRPC: %v", err)
				}
			}
		}
	}
	hints := service.NewCodeHintSource(services.Assignment, services.LessonContent, services.Exercise, repository.NewAICodeHintRepository(res.DB))
	svc := service.NewAIAssistantService(backend, hints)
	router.SetupAIRoutes(fiberApp.Group("/api"), res.Config, handler.NewAIHandler(svc, permChecker), res.Redis, permChecker)
	return closeAI
}
