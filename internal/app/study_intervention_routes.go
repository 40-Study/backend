package app

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerStudyInterventionRoutes wires the intervention quiz and the session analytics read. It
// reuses the study-assist scope access check so lesson/live membership rules stay in one place.
func registerStudyInterventionRoutes(app *fiber.App, res *Resources, repos *Repositories, services *Services, permissions *middleware.PermissionChecker, access service.StudyScopeAccess, studySvc *service.StudyAssistService) {
	analytics := service.NewStudySessionAnalyticsService(res.DB, studySvc, access, repos.ParentStudent)
	studySvc.WithAttentionRecorder(analytics) // Observe persists extended attention bins through the analytics tables
	router.SetupStudyInterventionRoutes(app.Group("/api"), res.Config, res.Redis, handler.NewStudyInterventionHandler(analytics, permissions))
}
