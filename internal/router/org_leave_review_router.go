package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupOrgLeaveReviewRoutes: danh sách đơn xin nghỉ của giảng viên trong MỘT tổ chức (trang /org/leave-requests). Chỉ đọc; duyệt
// và từ chối dùng /leave-requests/:requestId/approve|reject. Quyền: ORG_LEAVE_APPROVE trong đúng tổ chức trên URL và là tổ chức
// đang chọn (hoặc admin hệ thống theo vai đang chọn).
func SetupOrgLeaveReviewRoutes(api fiber.Router, cfg *config.Config, h *handler.TeacherLeaveReviewHandler, pc *middleware.PermissionChecker, rdb *redis.Client) {
	api.Get("/organizations/:organization_id/leave-requests",
		middleware.AuthMiddleware(cfg, rdb), pc.RequireOrgAnyPermission("organization_id", "ORG_LEAVE_APPROVE"), h.ListForOrg)
}
