package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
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
	// Ô chọn người dạy thay tìm theo từ khoá (gõ là gọi): hạn mức nhẹ theo user để không bị dùng dò danh sách giảng viên.
	review.Get("/:requestId/substitute-candidates", leaveCandidatesRateLimit(rdb), h.SubstituteCandidates)
	review.Post("/:requestId/approve", middleware.Audit(auditRec, model.AuditActionLeaveApprove, "teacher_leave_request", "requestId"), h.Approve)
	review.Post("/:requestId/reject", middleware.Audit(auditRec, model.AuditActionLeaveReject, "teacher_leave_request", "requestId"), h.Reject)
}

// leaveCandidatesRateLimit: 60 lần/phút mỗi user cho ô chọn người dạy thay (route đứng sau auth nên luôn có user_id).
func leaveCandidatesRateLimit(rdb *redis.Client) fiber.Handler {
	return middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: 60, Window: time.Minute, KeyPrefix: "rl:leave:candidates",
		KeyGenerator: func(c *fiber.Ctx) string {
			id, _ := c.Locals("user_id").(uuid.UUID)
			return id.String()
		},
		Message: "Bạn tìm người dạy thay quá nhanh, vui lòng thử lại sau ít phút.",
	})
}
