package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// NotStudentCode: mã ổn định khi vai trò đang hoạt động không phải học sinh.
const NotStudentCode = "NOT_STUDENT"

// requireActiveStudent chặn (403 NOT_STUDENT) request mà vai trò đang hoạt động trong token không phải học sinh (STUDENT,
// hoặc ORG_STUDENT khi đang ở tổ chức). Đứng SAU AuthMiddleware. Quyền trên buổi học (đang học lớp) kiểm ở service.
func requireActiveStudent(c *fiber.Ctx) error {
	if role, _ := c.Locals("active_role").(string); role != "STUDENT" && role != "ORG_STUDENT" {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"code":    NotStudentCode,
			"message": "Chức năng này chỉ dành cho học sinh.",
		})
	}
	return c.Next()
}

// SetupAbsenceRequestRoutes (Discord #6): phụ huynh xin phép vắng cho con, học sinh tự xin phép, giảng viên lớp duyệt/từ
// chối. Quyền chi tiết (liên kết phụ huynh-con, đang học lớp, quyền quản lý lớp) kiểm ở service.
func SetupAbsenceRequestRoutes(api fiber.Router, cfg *config.Config, h *handler.AbsenceRequestHandler, rdb *redis.Client) {
	auth := middleware.AuthMiddleware(cfg, rdb)

	parent := api.Group("/parent/children/:id/absence-requests", auth)
	parent.Get("/preview", h.PreviewForChild)
	parent.Post("/", h.Create)
	parent.Get("/", h.ListForChild)
	parent.Post("/:requestId/cancel", h.Cancel)

	student := api.Group("/student/absence-requests", auth, requireActiveStudent)
	student.Get("/preview", h.PreviewForStudent)
	student.Post("/", h.CreateForStudent)
	student.Get("/", h.ListForStudent)
	student.Post("/:requestId/cancel", h.CancelForStudent)

	teacher := api.Group("/absence-requests", auth)
	teacher.Get("/", h.ListForTeacher)
	teacher.Post("/:requestId/approve", h.Approve)
	teacher.Post("/:requestId/reject", h.Reject)
}
