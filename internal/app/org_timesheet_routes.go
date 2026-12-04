package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgTimesheetRoutes: bảng công theo tháng của tổ chức.
func registerOrgTimesheetRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, permChecker *middleware.PermissionChecker) {
	var authz service.ClassAuthorizer
	if permChecker != nil {
		authz = permChecker
	}
	svc := service.NewOrgTimesheetService(repository.NewOrgTimesheetRepository(res.DB), repos.Class, authz)
	router.SetupOrgTimesheetRoutes(fiberApp.Group("/api"), res.Config, handler.NewOrgTimesheetHandler(svc, permChecker), res.Redis, permChecker, services.AuditLog)
}
