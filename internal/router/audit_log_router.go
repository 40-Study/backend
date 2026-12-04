package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupAuditLogRoutes: xem nhật ký hoạt động quản trị. Quyền SYSTEM_SETTINGS_MANAGE (plan D4,
// dùng chung với cài đặt hệ thống/thông báo hàng loạt; AUDIT_LOGS_VIEW để sau).
func SetupAuditLogRoutes(api fiber.Router,
	cfg *config.Config,
	h *handler.AuditLogHandler,
	redis *redis.Client,
	permChecker *middleware.PermissionChecker) {
	admin := api.Group("/admin/audit-logs",
		middleware.AuthMiddleware(cfg, redis),
		permChecker.RequirePermissions("SYSTEM_SETTINGS_MANAGE"))
	admin.Get("/", h.List)
	admin.Get("/actions", h.Actions)

	// GD0 B0c: nhật ký của MỘT tổ chức cho người có ORG_AUDIT_VIEW trong đúng tổ chức đó và đang chọn tổ chức đó
	// (RequireOrgPermission), hoặc quản trị hệ thống. Handler ép bộ lọc organization_id theo URL.
	// Gắn auth trực tiếp lên route (không group.Use trên prefix "/organizations", xem M2-01 ở user_organization_role_router.go).
	orgAudit := permChecker.RequireOrgPermission("organization_id", "ORG_AUDIT_VIEW")
	auth := middleware.AuthMiddleware(cfg, redis)
	api.Get("/organizations/:organization_id/audit-logs", auth, orgAudit, h.List)
	api.Get("/organizations/:organization_id/audit-logs/actions", auth, orgAudit, h.Actions)
}
