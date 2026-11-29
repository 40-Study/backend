package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLearningSessionRoutes (lane BE-TRACK, contract C1): phiên học + focus rule-based, báo cáo phụ huynh, heatmap tua lại,
// thống kê theo câu hỏi, và nối thông báo phụ huynh child_absent/child_late/child_achievement vào điểm danh + huy hiệu.
// Tự dựng repo/service/handler ở đây (cùng lý do registerLessonAttachmentRoutes) để không sửa Repositories/Services/Handlers.
func registerLearningSessionRoutes(fiberApp *fiber.App, res *Resources, repos *Repositories, services *Services, permChecker *middleware.PermissionChecker) {
	svc := service.NewLearningSessionService(repository.NewLearningSessionRepository(res.DB), repos.Lesson, repos.Enrollment,
		repos.Course, services.Enrollment, services.ParentChild)
	quizStats := service.NewQuizQuestionStatsService(services.Quiz, repository.NewQuizQuestionStatsRepository(res.DB))
	router.SetupLearningSessionRoutes(fiberApp.Group("/api"), res.Config, handler.NewLearningSessionHandler(svc, permChecker),
		handler.NewQuizQuestionStatsHandler(quizStats, permChecker), res.Redis)

	parentNotice := newParentActivityNotifier(res, services)
	services.Schedule.WithParentNotifier(parentNotice)
	services.Achievement.WithParentNotifier(parentNotice)
}

// newParentActivityNotifier: notifier không giữ trạng thái nên mỗi nơi nối (điểm danh, huy hiệu, mốc chuỗi ở
// live_game_routes.go) dựng được một bản mà không phải truyền qua Services.
func newParentActivityNotifier(res *Resources, services *Services) *service.ParentActivityNotifier {
	return service.NewParentActivityNotifier(repository.NewParentStudentRepository(res.DB), repository.NewUserRepository(res.DB),
		services.Notification)
}
