package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrganizationRoutes đăng ký route quản lý tổ chức.
//
// C-04 (audit 260909): trước đây hàm này không nhận cfg/redis nên KHÔNG THỂ gắn
// AuthMiddleware — mọi request ẩn danh đều tạo/sửa/xóa được tổ chức. Đã thêm cfg, redis
// để gắn auth + permission cho các route ghi; GET danh sách/chi tiết vẫn public.
func SetupOrganizationRoutes(
	api fiber.Router,
	cfg *config.Config,
	organizationHandler *handler.OrganizationHandler,
	redis *redis.Client,
	permChecker *middleware.PermissionChecker,
	auditRec middleware.AuditRecorder,
) {
	authMiddleware := middleware.AuthMiddleware(cfg, redis)

	organizations := api.Group("/organizations")
	{
		// Tạo tổ chức mới: cần đăng nhập + quyền ORG_CREATE (chỉ SYSTEM_ADMIN theo data/roles.json
		// từ A-P0-4, QA 260927 — mô hình B2C không còn cho TEACHER tự tạo tổ chức).
		// Id tổ chức mới nằm trong response, handler đặt đích bằng SetAuditTarget.
		organizations.Post("/", authMiddleware, permChecker.RequirePermissions("ORG_CREATE"), middleware.Audit(auditRec, model.AuditActionOrganizationCreate, "organization", ""), organizationHandler.CreateOrganization)
		// A-P2-1 (QA 260927): trước đây danh sách/chi tiết tổ chức public hoàn toàn — người chưa
		// đăng nhập liệt kê được toàn bộ tổ chức. Đã grep web/src: GET /organizations chỉ được gọi
		// từ /admin/organizations và /admin/page.tsx (trang admin, luôn có token sẵn) — không màn
		// hình đăng ký/đăng nhập nào cần danh sách này trước khi có token, nên gate `auth` an toàn.
		organizations.Get("/", authMiddleware, organizationHandler.GetAllOrganizations)
		organizations.Get("/:id", authMiddleware, organizationHandler.GetOrganization)
		// Hồ sơ tổ chức cho màn cài đặt (GD0 B0d): cùng điều kiện với PUT /:id.
		organizations.Get("/:id/profile", authMiddleware, permChecker.RequireOrgPermission("id", "ORG_PROFILE_MANAGE"), organizationHandler.GetOrganizationProfile)
		// Sửa hồ sơ tổ chức (GD0): quản trị hệ thống, hoặc org role có ORG_PROFILE_MANAGE trong ĐÚNG tổ chức đó và đang chọn
		// tổ chức đó (RequireOrgPermission). Trước đây dùng ORG_ROLES_MANAGE.
		// Nhật ký gắn organization_id = :id (đã được RequireOrgPermission phân quyền), hiện trong nhật ký của tổ chức (B0c).
		organizations.Put("/:id", authMiddleware, permChecker.RequireOrgPermission("id", "ORG_PROFILE_MANAGE"), middleware.AuditOrg(auditRec, model.AuditActionOrganizationUpdate, "organization", "id", "id"), organizationHandler.UpdateOrganization)
		// Xoá tổ chức (kể cả hard_delete): CHỈ quản trị hệ thống (chốt 04/12/2026: chủ tổ chức không tự xoá tổ chức). Trước
		// đây ai có ORG_ROLES_MANAGE trong tổ chức (nay gồm cả ORG_ADMIN) xoá được, kể cả xoá cứng.
		organizations.Delete("/:id", authMiddleware, permChecker.RequirePermissions("SYSTEM_SETTINGS_MANAGE"), middleware.Audit(auditRec, model.AuditActionOrganizationDelete, "organization", "id"), organizationHandler.DeleteOrganization)
	}
}
