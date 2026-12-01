package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// CreateSessionFromSchedule POST /classes/:classId/sessions/from-schedule {schedule_id, date}: tạo buổi thật cho đúng một ngày
// của lịch lặp. 201 khi vừa tạo, 200 khi buổi của ngày đó đã có (gọi lại cùng yêu cầu); data là buổi, data.id để mở chi tiết.
func (h *ScheduleHandler) CreateSessionFromSchedule(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid class ID", "error": err.Error()})
	}
	var req dto.CreateSessionFromScheduleDTO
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
	session, created, err := h.service.CreateSessionFromSchedule(c.Context(), classID, actor, isAdmin, req)
	if err != nil {
		return scheduleFail(c, err, "Failed to create session from schedule", fiber.StatusBadRequest)
	}
	status, message := fiber.StatusOK, "Session already exists"
	if created {
		status, message = fiber.StatusCreated, "Session created successfully"
	}
	return c.Status(status).JSON(fiber.Map{"message": message, "data": session, "created": created})
}
