package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerDiscoveryRoutes: tìm bài học/quiz và đánh giá theo giảng viên. Đăng ký riêng (như registerTeacherContactRoutes)
// thay vì thêm tham số vào SetupAllRoutes; dịch vụ tự dựng từ DB và ReviewService sẵn có.
func registerDiscoveryRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker) {
	search := service.NewContentSearchService(repository.NewContentSearchRepository(res.DB))
	teacherReviews := service.NewTeacherReviewService(
		repository.NewPublicTeacherProfileRepository(res.DB), repository.NewTeacherReviewRepository(res.DB), services.Review)
	router.SetupDiscoveryRoutes(fiberApp.Group("/api"), res.Config, res.Redis,
		handler.NewContentSearchHandler(search), handler.NewTeacherReviewHandler(teacherReviews, permChecker))
}
