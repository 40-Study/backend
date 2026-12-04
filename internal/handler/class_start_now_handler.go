package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// ClassStartNowHandler phục vụ POST /api/classes/:classId/sessions/start-now ("Dạy ngay").
type ClassStartNowHandler struct {
	service     *service.ClassStartNowService
	permChecker *middleware.PermissionChecker
}

func NewClassStartNowHandler(svc *service.ClassStartNowService, permChecker *middleware.PermissionChecker) *ClassStartNowHandler {
	return &ClassStartNowHandler{service: svc, permChecker: permChecker}
}

func (h *ClassStartNowHandler) StartNow(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid class ID"})
	}
	actor, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return scheduleUnauthorized(c)
	}
	var req dto.StartClassNowDTO
	// Body tuỳ chọn: web có thể gọi không body để lấy mặc định (60 phút, không chủ đề).
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid request body"})
		}
	}
	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Validation failed", "errors": errs})
	}
	out, err := h.service.StartNow(c.Context(), classID, actor, isAdminActor(c, h.permChecker, actor), req)
	if err != nil {
		return scheduleFail(c, err, "Failed to start class now", fiber.StatusBadRequest)
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"message": "Class session started", "data": out})
}
