package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// TeacherAnalyticsOverviewHandler: GET /api/teacher/analytics/overview?months=6 — số liệu tổng quan của CHÍNH giảng
// viên đăng nhập (id lấy từ token, không có tham số chọn giảng viên khác).
type TeacherAnalyticsOverviewHandler struct {
	service *service.TeacherAnalyticsOverviewService
}

func NewTeacherAnalyticsOverviewHandler(svc *service.TeacherAnalyticsOverviewService) *TeacherAnalyticsOverviewHandler {
	return &TeacherAnalyticsOverviewHandler{service: svc}
}

func (h *TeacherAnalyticsOverviewHandler) Overview(c *fiber.Ctx) error {
	teacherID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || teacherID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	res, err := h.service.Overview(c.Context(), teacherID, c.QueryInt("months", 0))
	if err != nil {
		return RespondServiceError(c, err, "Không tải được thống kê tổng quan.")
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Teacher analytics overview retrieved successfully", "data": res})
}
