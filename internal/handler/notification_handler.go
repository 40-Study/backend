package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type NotificationHandler struct {
	svc service.NotificationServiceInterface
}

func NewNotificationHandler(svc service.NotificationServiceInterface) *NotificationHandler {
	return &NotificationHandler{svc: svc}
}

// ListNotifications GET /api/notifications
func (h *NotificationHandler) ListNotifications(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	result, err := h.svc.GetNotifications(userID, page, pageSize)
	if err != nil {
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"data": result})
}

// GetUnreadCount GET /api/notifications/unread-count
func (h *NotificationHandler) GetUnreadCount(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	count, err := h.svc.GetUnreadCount(userID)
	if err != nil {
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"data": fiber.Map{"unread_count": count}})
}

// MarkAsRead PATCH /api/notifications/:id/read
func (h *NotificationHandler) MarkAsRead(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return invalidIDResponse(c, "Mã thông báo không hợp lệ")
	}

	if err := h.svc.MarkAsRead(id, userID); err != nil {
		if errors.Is(err, service.ErrNotificationNotFound) {
			return notFoundResponse(c, "Không tìm thấy thông báo")
		}
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"message": "Marked as read"})
}

// MarkAllAsRead PATCH /api/notifications/read-all
func (h *NotificationHandler) MarkAllAsRead(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	if err := h.svc.MarkAllAsRead(userID); err != nil {
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"message": "All notifications marked as read"})
}

// DeleteNotification DELETE /api/notifications/:id
func (h *NotificationHandler) DeleteNotification(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return invalidIDResponse(c, "Mã thông báo không hợp lệ")
	}

	if err := h.svc.DeleteNotification(id, userID); err != nil {
		if errors.Is(err, service.ErrNotificationNotFound) {
			return notFoundResponse(c, "Không tìm thấy thông báo")
		}
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"message": "Deleted"})
}

// GetSettings GET /api/notifications/settings
func (h *NotificationHandler) GetSettings(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	result, err := h.svc.GetSettings(userID)
	if err != nil {
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"data": result})
}

// UpdateSettings PUT /api/notifications/settings
func (h *NotificationHandler) UpdateSettings(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	var req dto.UpdateNotificationSettingsDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ"})
	}

	result, err := h.svc.UpdateSettings(userID, req)
	if err != nil {
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.JSON(fiber.Map{"data": result})
}

// SendNotification POST /api/notifications/send
func (h *NotificationHandler) SendNotification(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Phiên đăng nhập không hợp lệ"})
	}

	var req dto.CreateNotificationDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ"})
	}

	if req.Title == "" || req.Content == "" || req.NotificationType == "" || len(req.UserIDs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Cần nhập tiêu đề, nội dung, loại thông báo và người nhận"})
	}

	if err := h.svc.SendNotification(req); err != nil {
		return RespondServiceError(c, err, "Không xử lý được thông báo, vui lòng thử lại")
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "Notification sent"})
}
