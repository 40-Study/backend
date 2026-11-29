package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLessonAttachmentRoutes (Discord #9): tự dựng repo/service/handler ở đây, cùng lý do với
// registerQA2BE3Routes — không phải sửa Repositories/Services/Handlers mà các lane khác đang đụng.
// File lưu ở MINIO_BUCKET_NAME vì bucket này luôn private (EnsureBuckets), tài liệu chỉ ra ngoài qua presigned.
func registerLessonAttachmentRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker) {
	svc := service.NewLessonAttachmentService(
		repository.NewLessonAttachmentRepository(res.DB),
		services.Lesson,
		res.MinioWrapper,
		res.Config.MinIOBucketName,
	)
	router.SetupLessonAttachmentRoutes(fiberApp.Group("/api"), res.Config, handler.NewLessonAttachmentHandler(svc, permChecker), res.Redis)
}
