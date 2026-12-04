package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerOrgContractRoutes: hợp đồng nhân sự. Tệp hợp đồng ở bucket private MINIO_BUCKET_NAME (EnsureBuckets giữ
// bucket này private), chỉ ra ngoài qua link ký.
func registerOrgContractRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, permChecker *middleware.PermissionChecker) {
	var authz service.ClassAuthorizer
	if permChecker != nil {
		authz = permChecker
	}
	contractSvc := service.NewOrgContractService(repository.NewOrgContractRepository(res.DB), repository.NewOrgStaffRepository(res.DB),
		repos.Class, authz, res.MinioWrapper, res.Config.MinIOBucketName)
	router.SetupOrgContractRoutes(fiberApp.Group("/api"), res.Config, handler.NewOrgContractHandler(contractSvc, permChecker), res.Redis, permChecker, services.AuditLog)
}
