package handler

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// CourseIntakeManager: phần của CourseIntakeService mà handler cần.
type CourseIntakeManager interface {
	Status(ctx context.Context, courseID, userID uuid.UUID) (bool, error)
	Subscribe(ctx context.Context, courseID, userID uuid.UUID) error
	Unsubscribe(ctx context.Context, courseID, userID uuid.UUID) error
}

// CourseIntakeHandler: đăng ký nhận thông báo khi khoá học theo lớp mở lớp (cần đăng nhập).
type CourseIntakeHandler struct {
	service CourseIntakeManager
}

func NewCourseIntakeHandler(service CourseIntakeManager) *CourseIntakeHandler {
	return &CourseIntakeHandler{service: service}
}

// intakeParams đọc course_id + người gọi; ok=false nghĩa là đã ghi xong phản hồi lỗi 400/401 (caller chỉ việc return nil, vì
// c.JSON trả nil khi ghi thành công nên không dùng được làm tín hiệu "lỗi").
func intakeParams(c *fiber.Ctx) (courseID, userID uuid.UUID, ok bool) {
	courseID, err := uuid.Parse(c.Params("course_id"))
	if err != nil {
		_ = invalidIDResponse(c, "Invalid course ID")
		return uuid.Nil, uuid.Nil, false
	}
	userID, err = extractUserID(c)
	if err != nil {
		_ = c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
		return uuid.Nil, uuid.Nil, false
	}
	return courseID, userID, true
}

func subscribedResponse(c *fiber.Ctx, subscribed bool) error {
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"data": fiber.Map{"subscribed": subscribed}})
}

// GetStatus - GET /api/courses/:course_id/intake-subscription → {"data":{"subscribed":bool}}.
func (h *CourseIntakeHandler) GetStatus(c *fiber.Ctx) error {
	courseID, userID, ok := intakeParams(c)
	if !ok {
		return nil
	}
	subscribed, err := h.service.Status(c.Context(), courseID, userID)
	if err != nil {
		return RespondServiceError(c, err, "Failed to get intake subscription")
	}
	return subscribedResponse(c, subscribed)
}

// Subscribe - POST (idempotent) → {"data":{"subscribed":true}}.
func (h *CourseIntakeHandler) Subscribe(c *fiber.Ctx) error {
	courseID, userID, ok := intakeParams(c)
	if !ok {
		return nil
	}
	if err := h.service.Subscribe(c.Context(), courseID, userID); err != nil {
		return RespondServiceError(c, err, "Failed to subscribe to course intake")
	}
	return subscribedResponse(c, true)
}

// Unsubscribe - DELETE → {"data":{"subscribed":false}}.
func (h *CourseIntakeHandler) Unsubscribe(c *fiber.Ctx) error {
	courseID, userID, ok := intakeParams(c)
	if !ok {
		return nil
	}
	if err := h.service.Unsubscribe(c.Context(), courseID, userID); err != nil {
		return RespondServiceError(c, err, "Failed to unsubscribe from course intake")
	}
	return subscribedResponse(c, false)
}
