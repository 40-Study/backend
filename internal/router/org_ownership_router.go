package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrgOwnershipRoutes: chuyển quyền sở hữu tổ chức (GD0 B0d). Chỉ cần đăng nhập ở route: service kiểm người gọi là chủ
// tổ chức theo TÊN vai ORG_OWNER (ORG_ADMIN có đủ quyền tổ chức nhưng bị 403 ORG_OWNER_ONLY), hoặc là người nhận của yêu
// cầu đang chờ. Vì không qua RequireOrgPermission nên dùng Audit (không phải AuditOrg); handler gắn tổ chức bằng
// SetAuditOrganization sau khi service đã xác nhận người gọi.
func SetupOrgOwnershipRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgOwnershipTransferHandler, rdb *redis.Client, auditRec middleware.AuditRecorder) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	org := api.Group("/organizations")
	org.Get("/:id/ownership-transfer", auth, h.Get)
	org.Post("/:id/ownership-transfer", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferRequest, "organization", "id"), h.Request)
	org.Delete("/:id/ownership-transfer", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferCancel, "organization", "id"), h.Cancel)
	org.Post("/:id/ownership-transfer/accept", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferAccept, "organization", "id"), h.Accept)
}
