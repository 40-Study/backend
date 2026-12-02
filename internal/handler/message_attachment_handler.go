package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// MessageAttachmentHandler: POST /api/attachments/upload (multipart, trường "file") — tải tệp lên trước, rồi gửi
// upload_id trong SendMessageRequest.attachments. DELETE /api/attachments/:uploadId gỡ một tệp chưa gửi của chính mình.
type MessageAttachmentHandler struct {
	service *service.MessageAttachmentService
}

func NewMessageAttachmentHandler(svc *service.MessageAttachmentService) *MessageAttachmentHandler {
	return &MessageAttachmentHandler{service: svc}
}

func (h *MessageAttachmentHandler) Upload(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	file, _ := c.FormFile("file")
	item, err := h.service.Upload(c.Context(), userID, file)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "Tải tệp lên thành công", "data": item})
}

// DeletePending: 200 khi gỡ được; 404 ATTACHMENT_NOT_FOUND khi id sai định dạng, không phải của người gọi, đã gửi hoặc đã gỡ.
func (h *MessageAttachmentHandler) DeletePending(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	uploadID, err := uuid.Parse(c.Params("uploadId"))
	if err != nil {
		return RespondServiceError(c, service.ErrMessageAttachmentNotFound, internalErrorMessage)
	}
	if err := h.service.DeletePending(c.Context(), userID, uploadID); err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(fiber.Map{"message": "Đã gỡ tệp đính kèm"})
}
