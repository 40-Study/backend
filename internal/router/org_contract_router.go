package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrgContractRoutes: hợp đồng nhân sự. Route phía tổ chức có RequireOrgAnyPermission (đọc
// ORG_CONTRACTS_VIEW/MANAGE, ghi ORG_CONTRACTS_MANAGE). /me, /:id và /:id/file-url chỉ cần đăng nhập: nhân sự xem được hợp
// đồng của CHÍNH mình dù không có quyền tổ chức (hay đang chọn tổ chức khác); service quyết định theo quyền hoặc chủ hồ sơ.
func SetupOrgContractRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgContractHandler, rdb *redis.Client,
	permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	c := api.Group("/organizations/:organization_id/contracts", middleware.AuthMiddleware(cfg, rdb))
	c.Get("/", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_VIEW", "ORG_CONTRACTS_MANAGE"), h.List)
	c.Get("/summary", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_VIEW", "ORG_CONTRACTS_MANAGE"), h.Summary)
	c.Get("/me", h.ListMine)
	c.Get("/:id", h.Get)
	c.Get("/:id/file-url", h.FileURL)
	c.Post("/", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionContractCreate, "org_contract", "", "organization_id"), h.Create)
	c.Put("/:id", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionContractUpdate, "org_contract", "id", "organization_id"), h.Update)
	c.Post("/:id/terminate", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionContractTerminate, "org_contract", "id", "organization_id"), h.Terminate)
	c.Delete("/:id", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionContractDelete, "org_contract", "id", "organization_id"), h.Delete)
	c.Post("/:id/file", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionContractUpdate, "org_contract", "id", "organization_id"), h.UploadFile)
	c.Delete("/:id/file", permChecker.RequireOrgAnyPermission("organization_id", "ORG_CONTRACTS_MANAGE"),
		middleware.AuditOrg(auditRec, model.AuditActionContractUpdate, "org_contract", "id", "organization_id"), h.DeleteFile)
}
