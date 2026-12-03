package handler

// schedule_proposal_handler.go: đề xuất lịch theo khung chương trình và xác nhận lịch (xem service/schedule_proposal.go).

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// sessionCancellerWithResult: service huỷ buổi trả kèm kết quả dồn bài / buổi bù.
type sessionCancellerWithResult interface {
	CancelSessionWithResult(ctx context.Context, id, actorID uuid.UUID, isAdmin bool, reason string) (*dto.SessionCancelResultDTO, error)
}

// ProposeSchedule: POST /api/schedule-proposals. Không lưu gì.
func (h *ScheduleHandler) ProposeSchedule(c *fiber.Ctx) error {
	var req dto.ScheduleProposalRequestDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid request body", "error": err.Error()})
	}
	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Validation failed", "errors": errs})
	}
	actor, isAdmin, ok := h.scheduleActor(c)
	if !ok {
		return scheduleUnauthorized(c)
	}
	proposal, err := h.service.ProposeSchedule(c.Context(), actor, isAdmin, req)
	if err != nil {
		return scheduleFail(c, err, "Failed to propose schedule", fiber.StatusBadRequest)
	}
	return c.JSON(fiber.Map{"message": "Schedule proposal", "data": proposal})
}

// ConfirmSchedulePlan: POST /api/classes/:classId/schedule-plan. Lưu lịch tuần + sinh các buổi trong một transaction.
func (h *ScheduleHandler) ConfirmSchedulePlan(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid class ID", "error": err.Error()})
	}
	var req dto.ConfirmSchedulePlanDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid request body", "error": err.Error()})
	}
	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Validation failed", "errors": errs})
	}
	actor, isAdmin, ok := h.scheduleActor(c)
	if !ok {
		return scheduleUnauthorized(c)
	}
	result, err := h.service.ConfirmSchedulePlan(c.Context(), classID, actor, isAdmin, req)
	if err != nil {
		return scheduleFail(c, err, "Failed to confirm schedule", fiber.StatusBadRequest)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "Schedule confirmed", "data": result})
}
