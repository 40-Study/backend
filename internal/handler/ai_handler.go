package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// AIHandler: /api/ai/* (contract C2). Mọi route đứng sau AuthMiddleware; quiz/generate gác thêm ở router.
type AIHandler struct {
	svc         *service.AIAssistantService
	permChecker *middleware.PermissionChecker
}

func NewAIHandler(svc *service.AIAssistantService, permChecker *middleware.PermissionChecker) *AIHandler {
	return &AIHandler{svc: svc, permChecker: permChecker}
}

// aiUnavailableBody: 503 ai_unavailable. Repo trả mã ở "code", contract C2 ghi "error": gửi cả hai cùng giá trị
// để web đọc theo trường nào cũng được.
func aiUnavailableBody() fiber.Map {
	return fiber.Map{"message": service.ErrAIUnavailable.Message, "code": service.AIUnavailableCode, "error": service.AIUnavailableCode}
}

func respondAIError(c *fiber.Ctx, err error) error {
	var hint *service.AIHintUnavailableError
	if errors.As(err, &hint) {
		body := aiUnavailableBody()
		body["error_category"] = hint.ErrorCategory
		body["hint_level"] = hint.HintLevel
		return c.Status(fiber.StatusServiceUnavailable).JSON(body)
	}
	if errors.Is(err, service.ErrAIUnavailable) {
		return c.Status(fiber.StatusServiceUnavailable).JSON(aiUnavailableBody())
	}
	return RespondServiceError(c, err, internalErrorMessage)
}

func aiUserID(c *fiber.Ctx) (uuid.UUID, bool) {
	id, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || id == uuid.Nil {
		_ = c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
		return uuid.Nil, false
	}
	return id, true
}

func aiBadBody(c *fiber.Ctx) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Dữ liệu gửi lên không hợp lệ."})
}

// Health handles GET /api/ai/health — luôn 200; AI tắt thì healthy:false.
func (h *AIHandler) Health(c *fiber.Ctx) error {
	return c.JSON(fiber.Map{"message": "success", "data": h.svc.Health(c.Context())})
}

func aiActiveRole(c *fiber.Ctx) string {
	role, _ := c.Locals("active_role").(string)
	if role == "" {
		return "STUDENT"
	}
	return role
}

// chatRole: vai trò đã xác thực gửi sang AI harness (STUDENT | TEACHER | PARENT | ADMIN). Danh sách ĐÓNG: active_role
// trong JWT là TÊN vai, và vai của tổ chức do tổ chức tự đặt tên (một tổ chức đặt được vai tên "ADMIN"), nên không
// tên nào được chuyển nguyên sang. Chỉ đúng ba tên vai hệ thống STUDENT/TEACHER/PARENT đi qua; SYSTEM_ADMIN thành
// ADMIN khi quyền quản trị còn hiệu lực trong DB; mọi tên khác là STUDENT (chỉ thấy dữ liệu của chính mình).
func (h *AIHandler) chatRole(c *fiber.Ctx, userID uuid.UUID) string {
	switch role := aiActiveRole(c); role {
	case "STUDENT", "TEACHER", "PARENT":
		return role
	case "SYSTEM_ADMIN":
		if isAdminActor(c, h.permChecker, userID) {
			return "ADMIN"
		}
	}
	return "STUDENT"
}

// Chat handles POST /api/ai/chat
func (h *AIHandler) Chat(c *fiber.Ctx) error {
	userID, ok := aiUserID(c)
	if !ok {
		return nil
	}
	var req dto.AIChatRequest
	if err := c.BodyParser(&req); err != nil {
		return aiBadBody(c)
	}
	out, err := h.svc.ChatWithRole(c.Context(), userID, h.chatRole(c, userID), req)
	if err != nil {
		return respondAIError(c, err)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// CodeHint handles POST /api/ai/code-hint
func (h *AIHandler) CodeHint(c *fiber.Ctx) error {
	userID, ok := aiUserID(c)
	if !ok {
		return nil
	}
	var req dto.AICodeHintRequest
	if err := c.BodyParser(&req); err != nil {
		return aiBadBody(c)
	}
	out, err := h.svc.CodeHint(c.Context(), userID, isAdminActor(c, h.permChecker, userID), req)
	if err != nil {
		return respondAIError(c, err)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// GenerateQuiz handles POST /api/ai/quiz/generate (COURSES_CREATE: giảng viên, admin qua "*").
func (h *AIHandler) GenerateQuiz(c *fiber.Ctx) error {
	if _, ok := aiUserID(c); !ok {
		return nil
	}
	var req dto.AIQuizGenerateRequest
	if err := c.BodyParser(&req); err != nil {
		return aiBadBody(c)
	}
	out, err := h.svc.GenerateQuiz(c.Context(), req)
	if err != nil {
		return respondAIError(c, err)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}
