package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupTeacherLeaveReviewRoutes: người có quyền trên lớp xem và duyệt/từ chối đơn xin nghỉ của giảng viên (cùng dáng
// /absence-requests). Quyền chi tiết (chủ lớp, giảng viên chính, quản trị tổ chức, admin; không tự duyệt) kiểm ở service.
// Duyệt/từ chối ghi nhật ký (leave.approve / leave.reject); tổ chức của dòng nhật ký do handler gắn từ lớp của đơn
// (SetAuditOrganization), không qua RequireOrgPermission vì route không mang id tổ chức.
func SetupTeacherLeaveReviewRoutes(api fiber.Router, cfg *config.Config, h *handler.TeacherLeaveReviewHandler, rdb *redis.Client, auditRec middleware.AuditRecorder) {
	review := api.Group("/leave-requests", middleware.AuthMiddleware(cfg, rdb))
	review.Get("/", h.List)
	review.Get("/:requestId", h.Get)
	review.Get("/:requestId/substitute-candidates", h.SubstituteCandidates)
	review.Post("/:requestId/approve", middleware.Audit(auditRec, model.AuditActionLeaveApprove, "teacher_leave_request", "requestId"), h.Approve)
	review.Post("/:requestId/reject", middleware.Audit(auditRec, model.AuditActionLeaveReject, "teacher_leave_request", "requestId"), h.Reject)
}
