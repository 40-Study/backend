package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
)

// registerOpenDesignRoutes: AI Studio của giáo viên — agent tool-calling đọc khoá học/bài giảng, phát timeline
// "thinking" qua WebSocket (sự kiện ai_studio.thinking) và lưu bản nháp vào bài giảng.
func registerOpenDesignRoutes(app *fiber.App, res *Resources, services *Services, notifier *socket.Notifier) {
	workspace := service.NewOpenDesignWorkspace(res.DB, services.Quiz, services.LessonContent)
	workspace.WithLessonSources(services.Exercise, nil)
	if res.MinioWrapper != nil { // con trỏ nil gói trong interface sẽ không còn là nil
		workspace.WithLessonSources(services.Exercise, res.MinioWrapper)
	}
	h := handler.NewOpenDesignHandler(service.NewOpenDesignService(res.Config)).WithRealtime(workspace, notifier)
	router.SetupOpenDesignRoutes(app.Group("/api"), res.Config, res.Redis, h)
}
