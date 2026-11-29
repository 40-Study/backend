package handler

import (
	"encoding/json"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// LearningSessionHandler: contract C1 (lane BE-TRACK) — phiên học, sự kiện, báo cáo phụ huynh, heatmap giảng viên.
type LearningSessionHandler struct {
	svc         *service.LearningSessionService
	permChecker *middleware.PermissionChecker
}

func NewLearningSessionHandler(svc *service.LearningSessionService, permChecker *middleware.PermissionChecker) *LearningSessionHandler {
	return &LearningSessionHandler{svc: svc, permChecker: permChecker}
}

const learningInternalError = "Không xử lý được yêu cầu phiên học. Vui lòng thử lại."

func learningUnauthorized(c *fiber.Ctx) error {
	return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
}

func learningInvalidBody(c *fiber.Ctx) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_BODY", "message": "Dữ liệu gửi lên không hợp lệ."})
}

// decodeLearningBody: KHÔNG dùng c.BodyParser — navigator.sendBeacon gửi Content-Type "text/plain;charset=UTF-8" mà BodyParser
// của Fiber từ chối (cùng lý do EnrollmentHandler.TrackProgressBeacon). Body rỗng được coi là "{}" (end qua beacon không cần body).
func decodeLearningBody(c *fiber.Ctx, out interface{}) bool {
	body := c.Body()
	if len(body) == 0 {
		return true
	}
	return json.Unmarshal(body, out) == nil
}

// Create POST /learning-sessions
func (h *LearningSessionHandler) Create(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return learningUnauthorized(c)
	}
	var req dto.CreateLearningSessionDTO
	if !decodeLearningBody(c, &req) {
		return learningInvalidBody(c)
	}
	if _, err := uuid.Parse(req.LessonID); err != nil {
		return invalidIDResponse(c, "lesson_id không hợp lệ.")
	}
	if req.ClientStartedAt.IsZero() {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "client_started_at là bắt buộc (ISO-8601)."})
	}
	out, err := h.svc.Create(c.Context(), userID, isAdminActor(c, h.permChecker, userID), req)
	if err != nil {
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": out})
}

func (h *LearningSessionHandler) sessionParams(c *fiber.Ctx) (userID, sessionID uuid.UUID, resp error, ok bool) {
	userID, isUser := c.Locals("user_id").(uuid.UUID)
	if !isUser || userID == uuid.Nil {
		return uuid.Nil, uuid.Nil, learningUnauthorized(c), false
	}
	sessionID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, uuid.Nil, invalidIDResponse(c, "ID phiên học không hợp lệ."), false
	}
	return userID, sessionID, nil, true
}

// AddEvents POST /learning-sessions/:id/events — nhận cả fetch (application/json) lẫn sendBeacon (text/plain).
func (h *LearningSessionHandler) AddEvents(c *fiber.Ctx) error {
	userID, sessionID, resp, ok := h.sessionParams(c)
	if !ok {
		return resp
	}
	var req dto.LearningEventsDTO
	if !decodeLearningBody(c, &req) {
		return learningInvalidBody(c)
	}
	if err := h.svc.AddEvents(c.Context(), sessionID, userID, req); err != nil {
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// End POST /learning-sessions/:id/end — idempotent; cũng nhận qua sendBeacon (body rỗng).
func (h *LearningSessionHandler) End(c *fiber.Ctx) error {
	userID, sessionID, resp, ok := h.sessionParams(c)
	if !ok {
		return resp
	}
	out, err := h.svc.End(c.Context(), sessionID, userID)
	if err != nil {
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}
