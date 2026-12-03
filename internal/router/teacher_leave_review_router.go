package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupTeacherLeaveReviewRoutes: người có quyền trên lớp xem và duyệt/từ chối đơn xin nghỉ của giảng viên (cùng dáng
// /absence-requests). Quyền chi tiết (chủ lớp, giảng viên chính, quản trị tổ chức, admin; không tự duyệt) kiểm ở service.
func SetupTeacherLeaveReviewRoutes(api fiber.Router, cfg *config.Config, h *handler.TeacherLeaveReviewHandler, rdb *redis.Client) {
	review := api.Group("/leave-requests", middleware.AuthMiddleware(cfg, rdb))
	review.Get("/", h.List)
	review.Get("/:requestId", h.Get)
	review.Post("/:requestId/approve", h.Approve)
	review.Post("/:requestId/reject", h.Reject)
}
