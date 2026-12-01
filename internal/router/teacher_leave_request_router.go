package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupTeacherLeaveRequestRoutes: đơn xin nghỉ của giảng viên. Mọi thao tác chỉ trên đơn của chính người gọi, kiểm ở service.
func SetupTeacherLeaveRequestRoutes(api fiber.Router, cfg *config.Config, h *handler.TeacherLeaveRequestHandler, rdb *redis.Client) {
	leave := api.Group("/me/leave-requests", middleware.AuthMiddleware(cfg, rdb))
	leave.Get("/", h.List)
	leave.Post("/", h.Create)
	leave.Get("/:id", h.Get)
	leave.Post("/:id/cancel", h.Cancel)
}
