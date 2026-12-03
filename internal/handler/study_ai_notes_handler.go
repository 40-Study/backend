package handler

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/middleware"
)

// StudyAINotesService: bật/tắt và đọc trạng thái ghi chú AI cả phòng (service.LivestreamService). Quyền điều hành
// (host, GV lớp, GV dạy thay, admin) được kiểm trong service.
type StudyAINotesService interface {
	SetAINotes(ctx context.Context, actor uuid.UUID, isAdmin bool, roomName string, enabled bool) (bool, error)
	GetAINotes(ctx context.Context, actor uuid.UUID, isAdmin bool, roomName string) (bool, error)
}

type StudyAINotesHandler struct {
	svc         StudyAINotesService
	permissions *middleware.PermissionChecker
}

func NewStudyAINotesHandler(svc StudyAINotesService, p *middleware.PermissionChecker) *StudyAINotesHandler {
	return &StudyAINotesHandler{svc: svc, permissions: p}
}

func (h *StudyAINotesHandler) room(c *fiber.Ctx) (userID uuid.UUID, isAdmin bool, roomName string, ok bool) {
	id, isUser := c.Locals("user_id").(uuid.UUID)
	if !isUser || id == uuid.Nil {
		_ = c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập."})
		return
	}
	roomName = c.Params("roomName")
	if roomName == "" || len(roomName) > 200 {
		_ = aiBadBody(c)
		return
	}
	return id, isAdminActor(c, h.permissions, id), roomName, true
}

// Set handles POST /api/study-assist/rooms/:roomName/ai-notes {enabled}.
func (h *StudyAINotesHandler) Set(c *fiber.Ctx) error {
	userID, admin, roomName, ok := h.room(c)
	if !ok {
		return nil
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if c.BodyParser(&in) != nil || in.Enabled == nil {
		return aiBadBody(c)
	}
	enabled, err := h.svc.SetAINotes(c.Context(), userID, admin, roomName, *in.Enabled)
	if err != nil {
		return respondForbiddenOrError(c, err)
	}
	return c.JSON(fiber.Map{"enabled": enabled})
}

// Get handles GET /api/study-assist/rooms/:roomName/ai-notes.
func (h *StudyAINotesHandler) Get(c *fiber.Ctx) error {
	userID, admin, roomName, ok := h.room(c)
	if !ok {
		return nil
	}
	enabled, err := h.svc.GetAINotes(c.Context(), userID, admin, roomName)
	if err != nil {
		return respondForbiddenOrError(c, err)
	}
	return c.JSON(fiber.Map{"enabled": enabled})
}
