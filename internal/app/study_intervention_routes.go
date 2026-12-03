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
	// Observe persists extended attention bins through the recorder. The hook (StudyAssistService.WithAttentionRecorder)
	// comes with the transcript/Observe lane; until it is merged this is a no-op, afterwards it connects Observe to the
	// analytics tables. Drop the assertion once both lanes are in.
	if hook, ok := interface{}(studySvc).(interface {
		WithAttentionRecorder(service.AttentionBinRecorder) *service.StudyAssistService
	}); ok {
		hook.WithAttentionRecorder(analytics)
	}
	router.SetupStudyInterventionRoutes(app.Group("/api"), res.Config, res.Redis, handler.NewStudyInterventionHandler(analytics, permissions))
}
