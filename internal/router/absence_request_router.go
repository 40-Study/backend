package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupAbsenceRequestRoutes (Discord #6): phụ huynh xin phép vắng cho con, giảng viên lớp duyệt/từ chối. Quyền chi tiết
// (liên kết phụ huynh-con, quyền quản lý lớp) kiểm ở service.
func SetupAbsenceRequestRoutes(api fiber.Router, cfg *config.Config, h *handler.AbsenceRequestHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)

	parent := api.Group("/parent/children/:id/absence-requests", auth)
	parent.Post("/", h.Create)
	parent.Get("/", h.ListForChild)
	parent.Post("/:requestId/cancel", h.Cancel)

	teacher := api.Group("/absence-requests", auth)
	teacher.Get("/", h.ListForTeacher)
	teacher.Post("/:requestId/approve", h.Approve)
	teacher.Post("/:requestId/reject", h.Reject)
}
