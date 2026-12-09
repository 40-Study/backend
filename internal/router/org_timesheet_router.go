package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrgTimesheetRoutes: bảng công theo tháng. Phía tổ chức có RequireOrgAnyPermission (xem
// ORG_TIMESHEETS_VIEW/APPROVE, ghi ORG_TIMESHEETS_APPROVE). Phía giảng viên (/me/...) chỉ cần đăng nhập: giảng viên không
// cần quyền tổ chức để xem / xác nhận bảng công của CHÍNH mình; service chỉ nhận người gọi làm chủ dòng.
func SetupOrgTimesheetRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgTimesheetHandler, rdb *redis.Client,
	permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	api.Get("/me/timesheet-organizations/:month", middleware.AuthMiddleware(cfg, rdb), h.MyOrganizations)
	ts := api.Group("/organizations/:organization_id/timesheets", middleware.AuthMiddleware(cfg, rdb))
	ts.Get("/me/:month", h.My)
	ts.Post("/me/:month/confirm", middleware.Audit(auditRec, model.AuditActionTimesheetSubmit, "organization", "organization_id"), h.Confirm)
	ts.Get("/:month", permChecker.RequireOrgAnyPermission("organization_id", "ORG_TIMESHEETS_VIEW", "ORG_TIMESHEETS_APPROVE"), h.ListMonth)
	ts.Get("/:month/teachers/:teacherId/sessions", permChecker.RequireOrgAnyPermission("organization_id", "ORG_TIMESHEETS_VIEW", "ORG_TIMESHEETS_APPROVE"), h.Sessions)
	ts.Post("/:month/generate", permChecker.RequireOrgAnyPermission("organization_id", "ORG_TIMESHEETS_APPROVE"), h.Generate)
	ts.Post("/:month/teachers/:teacherId/approve", permChecker.RequireOrgAnyPermission("organization_id", "ORG_TIMESHEETS_APPROVE"),
		middleware.AuditOrg(auditRec, model.AuditActionTimesheetApprove, "user", "teacherId", "organization_id"), h.Approve)
	ts.Post("/:month/lock", permChecker.RequireOrgAnyPermission("organization_id", "ORG_TIMESHEETS_APPROVE"),
		middleware.AuditOrg(auditRec, model.AuditActionTimesheetApprove, "organization", "organization_id", "organization_id"), h.LockMonth)
}
