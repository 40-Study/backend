package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrgCourseRoutes: khoá học của tổ chức. Quyền đọc theo đúng tổ chức trên URL (RequireOrgAnyPermission): xem, quản lý
// hoặc duyệt nội bộ khoá của tổ chức (cùng tập quyền orgCourseReadPerms ở service/org_access.go). Sửa khoá đi qua /courses như
// cũ (service nâng quyền cho người quản lý tổ chức). Duyệt nội bộ khoá của tổ chức ở dưới.
func SetupOrgCourseRoutes(
	api fiber.Router,
	cfg *config.Config,
	courseHandler *handler.CourseHandler,
	approvalHandler *handler.ApprovalHandler,
	redis *redis.Client,
	permChecker *middleware.PermissionChecker,
	auditRec middleware.AuditRecorder,
) {
	auth := middleware.AuthMiddleware(cfg, redis)
	api.Get("/organizations/:organization_id/courses", auth,
		permChecker.RequireOrgAnyPermission("organization_id", "ORG_COURSES_VIEW", "ORG_COURSES_MANAGE", "COURSES_APPROVE_OWN_ORG"),
		courseHandler.GetOrganizationCourses)

	// Duyệt nội bộ: tổ chức duyệt khoá của mình TRƯỚC khi khoá lên hàng chờ admin hệ thống (/admin/courses). Cần
	// COURSES_APPROVE_OWN_ORG trong đúng tổ chức trên URL; nhật ký gắn tổ chức đó.
	api.Post("/organizations/:organization_id/courses/:id/approve", auth, permChecker.RequireOrgAnyPermission("organization_id", "COURSES_APPROVE_OWN_ORG"),
		middleware.AuditOrg(auditRec, model.AuditActionCourseOrgReviewApprove, "course", "id", "organization_id"), approvalHandler.OrgApproveCourse)
	api.Post("/organizations/:organization_id/courses/:id/reject", auth, permChecker.RequireOrgAnyPermission("organization_id", "COURSES_APPROVE_OWN_ORG"),
		middleware.AuditOrg(auditRec, model.AuditActionCourseOrgReviewReject, "course", "id", "organization_id"), approvalHandler.OrgRejectCourse)
}
