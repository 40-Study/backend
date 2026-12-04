package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgStaffRoutes: hồ sơ nhân sự của tổ chức. Tự dựng repo/service/handler
// ở đây (như registerLessonAttachmentRoutes) để không sửa Repositories/Services/Handlers mà các lane khác đang đụng.
func registerOrgStaffRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, permChecker *middleware.PermissionChecker) {
	var authz service.ClassAuthorizer
	if permChecker != nil {
		authz = permChecker
	}
	api := fiberApp.Group("/api")
	staffSvc := service.NewOrgStaffService(repository.NewOrgStaffRepository(res.DB), repos.Class, authz)
	router.SetupOrgStaffRoutes(api, res.Config, handler.NewOrgStaffHandler(staffSvc, permChecker), res.Redis, permChecker, services.AuditLog)
}
