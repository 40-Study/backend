package handler

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

// TeacherContactHandler phục vụ GET /api/teachers/me/contacts: danh bạ người giáo viên nhắn được.
type TeacherContactHandler struct {
	service *service.TeacherContactService
}

func NewTeacherContactHandler(svc *service.TeacherContactService) *TeacherContactHandler {
	return &TeacherContactHandler{service: svc}
}

// parseOptionalUUID: rỗng -> nil; sai định dạng -> lỗi 400 có tên tham số.
func parseOptionalUUID(c *fiber.Ctx, name string) (*uuid.UUID, error) {
	raw := c.Query(name)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, &apperr.KnownError{Status: fiber.StatusBadRequest, Code: "INVALID_" + strings.ToUpper(name), Message: name + " không hợp lệ."}
	}
	return &id, nil
}

func (h *TeacherContactHandler) GetMyContacts(c *fiber.Ctx) error {
	teacherID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || teacherID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	classID, err := parseOptionalUUID(c, "class_id")
	if err != nil {
		return RespondServiceError(c, err, "Không đọc được bộ lọc.")
	}
	courseID, err := parseOptionalUUID(c, "course_id")
	if err != nil {
		return RespondServiceError(c, err, "Không đọc được bộ lọc.")
	}
	res, err := h.service.ListContacts(c.Context(), teacherID, c.Query("q"), c.Query("kind"), classID, courseID, c.QueryInt("limit", 0))
	if err != nil {
		return RespondServiceError(c, err, "Không tải được danh bạ.")
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Contacts retrieved successfully", "data": res})
}
