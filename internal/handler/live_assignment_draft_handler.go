package handler

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

type liveDraftPublisher interface {
	PublishDraft(ctx context.Context, actorID, draftID uuid.UUID) (*service.LivePublishedAssignment, error)
}

// LiveAssignmentDraftHandler: giảng viên bấm "Giao ngay" trên thẻ bài tập AI soạn trong phòng live.
type LiveAssignmentDraftHandler struct{ drafts liveDraftPublisher }

func NewLiveAssignmentDraftHandler(drafts liveDraftPublisher) *LiveAssignmentDraftHandler {
	return &LiveAssignmentDraftHandler{drafts: drafts}
}

// Publish handles POST /api/assignments/ai-drafts/:id/publish: tạo bài từ bản nháp, nhập test, công bố cho buổi live.
func (h *LiveAssignmentDraftHandler) Publish(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	draftID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return RespondServiceError(c, service.ErrLiveDraftNotFound, internalErrorMessage)
	}
	out, err := h.drafts.PublishDraft(c.Context(), userID, draftID)
	if err != nil {
		var toolErr *service.AIToolError
		if errors.As(err, &toolErr) {
			status := fiber.StatusBadRequest
			if toolErr.Code == service.AIToolPermissionDenied {
				status = fiber.StatusForbidden
			}
			return c.Status(status).JSON(fiber.Map{"code": "AI_DRAFT_" + toolErr.Code, "message": toolErr.Message, "error": toolErr.Message})
		}
		if errors.Is(err, service.ErrAssignmentForbidden) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": service.ErrAssignmentForbidden.Error()})
		}
		return assignmentWriteFail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": out})
}
