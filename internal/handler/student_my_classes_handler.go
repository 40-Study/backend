package handler

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// StudentMyClassesLister: phần của ClassSelectionService mà GET /me/classes cần.
type StudentMyClassesLister interface {
	MyClasses(ctx context.Context, userID uuid.UUID) ([]dto.StudentMyClassDTO, error)
}

type StudentMyClassesHandler struct {
	service StudentMyClassesLister
}

func NewStudentMyClassesHandler(service StudentMyClassesLister) *StudentMyClassesHandler {
	return &StudentMyClassesHandler{service: service}
}

// GetMyClasses - GET /api/me/classes (cần đăng nhập): mọi lớp người gọi đang học (kể cả lớp không gắn khoá), {"data": [...]}.
func (h *StudentMyClassesHandler) GetMyClasses(c *fiber.Ctx) error {
	userID, err := extractUserID(c)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	classes, err := h.service.MyClasses(c.Context(), userID)
	if err != nil {
		return RespondServiceError(c, err, "Failed to get my classes")
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": classes})
}
