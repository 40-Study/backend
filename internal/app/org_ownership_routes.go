package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgOwnershipRoutes: chuyển quyền sở hữu tổ chức (GD0 B0d) - /organizations/:id/ownership-transfer[/accept].
// Dùng khoá phí sàn của module phí sàn: tổ chức đang hết hạn phí không chuyển được quyền.
func registerOrgOwnershipRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, fee *platformFeeModule) {
	var feeLock service.OrgFeeLockChecker
	if fee != nil && fee.Lock != nil {
		feeLock = fee.Lock
	}
	svc := service.NewOrgOwnershipTransferService(repos.UserOrganizationRole, repos.Organization, repos.User, res.Redis,
		feeLock, services.Auth, res.Config)
	router.SetupOrgOwnershipRoutes(fiberApp.Group("/api"), res.Config, handler.NewOrgOwnershipTransferHandler(svc), res.Redis, services.AuditLog)
}
