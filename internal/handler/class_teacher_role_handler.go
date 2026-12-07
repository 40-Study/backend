package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/utils"
)

// ChangeTeacherRole PUT /classes/:id/teachers/:teacherId {role}: đổi vai giảng viên của lớp. Nâng lên primary thì giảng viên chính cũ
// thành assistant trong cùng transaction; lớp cá nhân chỉ có trợ giảng thêm vào (409 PERSONAL_CLASS_ASSISTANT_ONLY).
func (h *ClassHandler) ChangeTeacherRole(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid class ID", "error": err.Error()})
	}
	teacherID, err := uuid.Parse(c.Params("teacherId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid teacher ID", "error": err.Error()})
	}
	var req dto.ChangeTeacherRoleDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Invalid request body", "error": err.Error()})
	}
	if errs := utils.ValidateStruct(req); errs != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Validation failed", "errors": errs})
	}
	actorUserID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	out, err := h.service.ChangeTeacherRole(c.Context(), classID, teacherID, actorUserID, isAdminActor(c, h.permChecker, actorUserID), req.Role)
	if err != nil {
		if status := classErrorStatus(err); status != 0 {
			return c.Status(status).JSON(classErrorBody(err))
		}
		return RespondServiceError(c, err, internalErrorMessage)
	}
	h.auditClassByID(c, classID, actorUserID, map[string]any{"teacher_id": teacherID.String(), "role": req.Role})
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Teacher role updated successfully", "data": out})
}
