package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// NotTeacherCode: mã ổn định khi vai trò đang dùng không phải giáo viên.
const NotTeacherCode = "NOT_TEACHER"

// requireActiveTeacher chặn (403 NOT_TEACHER) request mà vai trò đang hoạt động trong token không phải TEACHER.
// Đứng SAU AuthMiddleware (đọc c.Locals("active_role")).
func requireActiveTeacher(c *fiber.Ctx) error {
	if role, _ := c.Locals("active_role").(string); role != "TEACHER" {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"code":    NotTeacherCode,
			"message": "Chức năng này chỉ dành cho giáo viên.",
		})
	}
	return c.Next()
}

// SetupTeacherContactRoutes: GET /api/teachers/me/contacts. Đăng ký riêng (không thêm tham số vào SetupAllRoutes)
// như các route cùng lane; không đụng GET /teachers/:id vì đường dẫn có hai đoạn.
func SetupTeacherContactRoutes(api fiber.Router, cfg *config.Config, h *handler.TeacherContactHandler, rdb *redis.Client) {
	api.Get("/teachers/me/contacts", middleware.AuthMiddleware(cfg, rdb), requireActiveTeacher, h.GetMyContacts)
}
