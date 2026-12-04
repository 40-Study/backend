package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrgStaffRoutes: hồ sơ nhân sự của tổ chức. RequireOrgAnyPermission chặn sớm theo tổ chức trên URL
// (org role đúng tổ chức và đó là tổ chức đang chọn, hoặc quản trị hệ thống); service kiểm lại bằng orgAllows. Quyền ghi
// ORG_STAFF_MANAGE, đọc ORG_STAFF_VIEW hoặc ORG_STAFF_MANAGE. RequireOrgAnyPermission viết thẳng ở từng route (test
// audit_org_guard_test đọc mã nguồn để chắc AuditOrg đứng sau nó).
func SetupOrgStaffRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgStaffHandler, rdb *redis.Client,
	permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	staff := api.Group("/organizations/:organization_id/staff", middleware.AuthMiddleware(cfg, rdb))
	staff.Get("/", permChecker.RequireOrgAnyPermission("organization_id", "ORG_STAFF_VIEW", "ORG_STAFF_MANAGE"), h.List)
	staff.Get("/:id", permChecker.RequireOrgAnyPermission("organization_id", "ORG_STAFF_VIEW", "ORG_STAFF_MANAGE"), h.Get)
	staff.Post("/", permChecker.RequireOrgAnyPermission("organization_id", "ORG_STAFF_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionStaffCreate, "org_staff", "", "organization_id"), h.Create)
	staff.Put("/:id", permChecker.RequireOrgAnyPermission("organization_id", "ORG_STAFF_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionStaffUpdate, "org_staff", "id", "organization_id"), h.Update)
	staff.Delete("/:id", permChecker.RequireOrgAnyPermission("organization_id", "ORG_STAFF_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionStaffDelete, "org_staff", "id", "organization_id"), h.Delete)
}
