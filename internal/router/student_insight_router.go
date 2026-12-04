package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupStudentInsightRoutes: quản lý học viên của giảng viên (cảnh báo, chỉ số, hồ sơ học tập, ngưỡng) và chuỗi ngày học
// của học viên. Phạm vi lớp/học viên kiểm ở service (người ngoài phạm vi nhận 404).
func SetupStudentInsightRoutes(api fiber.Router, cfg *config.Config, h *handler.StudentInsightHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)

	alerts := api.Group("/teachers/me/student-alerts", auth)
	alerts.Get("/", h.ListAlerts)
	alerts.Post("/recompute", h.RecomputeAlerts)
	alerts.Post("/:id/dismiss", h.DismissAlert)

	insights := api.Group("/teachers/me/student-insights", auth)
	insights.Get("/", h.ListStudents)
	insights.Get("/:studentId", h.GetProfile)
	insights.Get("/:studentId/assignments", h.GetAssignments)
	insights.Get("/:studentId/attendance", h.GetAttendance)
	insights.Get("/:studentId/grades", h.GetGrades)
	insights.Get("/:studentId/progress", h.GetProgress)
	insights.Get("/:studentId/ai-evaluations", h.GetEvaluations)

	th := api.Group("/teachers/me/alert-thresholds", auth)
	th.Get("/", h.GetMyThresholds)
	th.Put("/", h.PutMyThresholds)
	th.Get("/classes/:classId", h.GetClassThresholds)
	th.Put("/classes/:classId", h.PutClassThresholds)
	th.Delete("/classes/:classId", h.DeleteClassThresholds)
	th.Get("/classes/:classId/students/:studentId", h.GetStudentThresholds)
	th.Put("/classes/:classId/students/:studentId", h.PutStudentThresholds)
	th.Delete("/classes/:classId/students/:studentId", h.DeleteStudentThresholds)

	api.Get("/student/learning-streak", auth, requireActiveStudent, h.GetMyLearningStreak)
}
