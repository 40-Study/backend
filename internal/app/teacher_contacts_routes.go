package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
)

// registerTeacherContactRoutes: danh bạ giáo viên (plan 261130-teacher-new-conversation, phase 01). Dùng cùng
// TeacherReachRepository với guard tạo cuộc trò chuyện (services.go) nên danh bạ và guard không thể lệch nhau.
func registerTeacherContactRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, notifier *socket.Notifier) {
	svc := service.NewTeacherContactService(repos.TeacherReach, notifier)
	router.SetupTeacherContactRoutes(fiberApp.Group("/api"), res.Config, handler.NewTeacherContactHandler(svc), res.Redis)
}
