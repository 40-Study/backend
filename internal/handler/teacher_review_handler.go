package handler

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

type TeacherReviewHandler struct {
	service *service.TeacherReviewService
	// permChecker: admin hệ thống thấy tên thật của người đánh giá bất kể cài đặt (cùng luật ReviewHandler). nil = không ai.
	permChecker *middleware.PermissionChecker
}

func NewTeacherReviewHandler(s *service.TeacherReviewService, permChecker *middleware.PermissionChecker) *TeacherReviewHandler {
	return &TeacherReviewHandler{service: s, permChecker: permChecker}
}

// List GET /teachers/:id/reviews?page=&page_size= (công khai): đánh giá mọi khoá published của giảng viên, mới nhất trước.
func (h *TeacherReviewHandler) List(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid teacher ID", "code": "ERR_VALIDATION"})
	}
	// Người xem lấy từ token (OptionalAuth), không bao giờ từ query; khách = không gắn.
	ctx := context.Context(c.Context())
	if viewer, ok := c.Locals("user_id").(uuid.UUID); ok && viewer != uuid.Nil {
		ctx = service.WithAuthorViewer(ctx, viewer, isAdminActor(c, h.permChecker, viewer))
	}
	out, err := h.service.List(ctx, id, c.QueryInt("page", 1), c.QueryInt("page_size", 10))
	if err != nil {
		if errors.Is(err, service.ErrTeacherPublicProfileNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"message": "Teacher not found", "code": apperr.NotFoundCode})
		}
		return RespondServiceError(c, err, "Failed to retrieve teacher reviews")
	}
	return c.JSON(fiber.Map{"message": "Teacher reviews retrieved successfully", "data": out})
}
