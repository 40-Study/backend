package handler

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// OpenClassesLister: phần của ClassSelectionService mà handler cần.
type OpenClassesLister interface {
	OpenClasses(ctx context.Context, courseID, viewerID uuid.UUID) ([]dto.OpenClassDTO, error)
	MyClassInCourse(ctx context.Context, userID, courseID uuid.UUID) (*dto.MyClassDTO, error)
}

// OpenClassesHandler: danh sách lớp đang mở của một khoá, công khai (khách xem được) để học viên chọn lớp trước khi mua.
type OpenClassesHandler struct {
	service OpenClassesLister
}

func NewOpenClassesHandler(service OpenClassesLister) *OpenClassesHandler {
	return &OpenClassesHandler{service: service}
}

// GetOpenClasses - GET /api/courses/:course_id/open-classes (đăng nhập tuỳ chọn: người đăng nhập nhận is_member).
func (h *OpenClassesHandler) GetOpenClasses(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("course_id"))
	if err != nil {
		return invalidIDResponse(c, "Invalid course ID")
	}
	viewerID, _ := c.Locals("user_id").(uuid.UUID) // khách: uuid.Nil
	classes, err := h.service.OpenClasses(c.Context(), courseID, viewerID)
	if err != nil {
		return RespondServiceError(c, err, "Failed to get open classes")
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": classes})
}

// GetMyClass - GET /api/courses/:course_id/my-class (cần đăng nhập): lớp người gọi đang học trong khoá, hoặc {"data": null}.
func (h *OpenClassesHandler) GetMyClass(c *fiber.Ctx) error {
	courseID, err := uuid.Parse(c.Params("course_id"))
	if err != nil {
		return invalidIDResponse(c, "Invalid course ID")
	}
	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	mine, err := h.service.MyClassInCourse(c.Context(), userID, courseID)
	if err != nil {
		return RespondServiceError(c, err, "Failed to get my class")
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": mine})
}
