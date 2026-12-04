package handler

import (
	"context"
	"errors"
	"io"
	"log"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
)

// OpenDesignThinkingEvent: sự kiện WebSocket mang timeline "thinking" của AI Studio (tới mọi kết nối của giáo viên).
const OpenDesignThinkingEvent = "ai_studio.thinking"

type OpenDesignHandler struct {
	service   *service.OpenDesignService
	workspace *service.OpenDesignWorkspace
	notifier  *socket.Notifier
}

func NewOpenDesignHandler(s *service.OpenDesignService) *OpenDesignHandler {
	return &OpenDesignHandler{service: s}
}

// WithRealtime gắn bối cảnh khoá học (tool của agent + lưu vào bài giảng) và kênh socket phát timeline.
func (h *OpenDesignHandler) WithRealtime(workspace *service.OpenDesignWorkspace, notifier *socket.Notifier) *OpenDesignHandler {
	h.workspace, h.notifier = workspace, notifier
	return h
}

// scopedWorkspace trả workspace theo vai đang dùng của phiên: quản trị hệ thống được coi như chủ mọi khoá học,
// giáo viên chỉ thấy và lưu vào khoá học, lớp của mình. Router đã chặn mọi vai khác.
func (h *OpenDesignHandler) scopedWorkspace(c *fiber.Ctx) *service.OpenDesignWorkspace {
	if h.workspace != nil && c.Locals("active_role") == "SYSTEM_ADMIN" {
		return h.workspace.AsAdmin()
	}
	return h.workspace
}

func (h *OpenDesignHandler) agentWorkspace(c *fiber.Ctx) service.DesignWorkspace {
	if h.workspace == nil {
		return nil
	}
	return h.scopedWorkspace(c)
}

func (h *OpenDesignHandler) Status(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"data": fiber.Map{"configured": h.service.Configured(), "provider": "ForteX AI"}})
}

func (h *OpenDesignHandler) Document(c *fiber.Ctx) error {
	file, err := c.FormFile("file")
	if err != nil || file.Size > service.MaxTeachingFileBytes {
		return c.Status(400).JSON(fiber.Map{"message": service.ErrTeachingFile.Error()})
	}
	stream, err := file.Open()
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"message": service.ErrTeachingFile.Error()})
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, service.MaxTeachingFileBytes+1))
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"message": service.ErrTeachingFile.Error()})
	}
	document, err := service.ExtractTeachingDocument(file.Filename, raw)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"message": err.Error()})
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"data": document})
}

func (h *OpenDesignHandler) Generate(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	if len(c.Body()) > 450000 {
		return c.Status(413).JSON(fiber.Map{"message": "Yêu cầu quá lớn."})
	}
	var input service.DesignRequest
	if c.BodyParser(&input) != nil {
		return c.Status(400).JSON(fiber.Map{"message": "Yêu cầu không hợp lệ."})
	}
	if _, err := uuid.Parse(input.RequestID); err != nil {
		return c.Status(400).JSON(fiber.Map{"message": "request_id không hợp lệ."})
	}
	var emit service.DesignEmitter
	if h.notifier != nil {
		emit = func(ev service.DesignEvent) { h.notifier.SendToUser(userID, OpenDesignThinkingEvent, ev) }
	}
	result, err := h.service.RunAgent(c.UserContext(), userID.String(), input, h.agentWorkspace(c), emit)
	if err != nil {
		status := fiber.StatusBadGateway
		switch {
		case errors.Is(err, service.ErrDesignInput):
			status = 400
		case errors.Is(err, service.ErrDesignLessonNotFound):
			status = 404
		case errors.Is(err, service.ErrDesignNotConfigured), errors.Is(err, service.ErrDesignNeedsAgent), errors.Is(err, service.ErrDesignAutoNeedsAgent):
			status = 503
		case errors.Is(err, service.ErrDesignBusy):
			status = 409
		case errors.Is(err, service.ErrDesignRateLimit):
			status = 429
		case errors.Is(err, context.Canceled):
			status = 409
			err = errors.New("Đã huỷ yêu cầu AI.")
		case errors.Is(err, context.DeadlineExceeded):
			status = 504
			err = errors.New("Hệ thống AI phản hồi quá lâu. Hãy thử lại.")
		}
		return c.Status(status).JSON(fiber.Map{"message": err.Error()})
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"data": result})
}

func (h *OpenDesignHandler) Cancel(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.SendStatus(401)
	}
	var input struct {
		RequestID string `json:"request_id"`
	}
	if c.BodyParser(&input) != nil {
		return c.SendStatus(400)
	}
	if _, err := uuid.Parse(input.RequestID); err != nil {
		return c.SendStatus(400)
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"cancelled": h.service.Cancel(userID.String(), input.RequestID)}})
}

// Context: cây khoá học › chương › bài giảng của giáo viên (chọn bối cảnh / nơi lưu).
func (h *OpenDesignHandler) Context(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	if h.workspace == nil {
		return c.JSON(fiber.Map{"data": []service.DesignCourseOutline{}})
	}
	outline, err := h.scopedWorkspace(c).Outline(c.UserContext(), userID)
	if err != nil {
		return c.Status(500).JSON(fiber.Map{"message": "Không đọc được danh sách khoá học."})
	}
	c.Set("Cache-Control", "no-store")
	return c.JSON(fiber.Map{"data": outline})
}

// Save: lưu bản nháp (giáo viên đã xác nhận) vào một bài giảng của khoá học do họ phụ trách.
func (h *OpenDesignHandler) Save(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	if h.workspace == nil {
		return c.Status(503).JSON(fiber.Map{"message": "Chưa bật lưu vào bài giảng."})
	}
	if len(c.Body()) > 400000 {
		return c.Status(413).JSON(fiber.Map{"message": "Yêu cầu quá lớn."})
	}
	var input struct {
		LessonID string                    `json:"lesson_id"`
		Artifact *service.TeachingArtifact `json:"artifact"`
	}
	if c.BodyParser(&input) != nil || input.Artifact == nil {
		return c.Status(400).JSON(fiber.Map{"message": "Yêu cầu không hợp lệ."})
	}
	lessonID, err := uuid.Parse(input.LessonID)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"message": "Hãy chọn bài giảng để lưu."})
	}
	if service.ValidateTeachingArtifact(input.Artifact) != nil {
		return c.Status(400).JSON(fiber.Map{"message": "Bản nháp chưa hợp lệ. Hãy kiểm tra lại nội dung trước khi lưu."})
	}
	result, err := h.scopedWorkspace(c).Save(c.UserContext(), userID, lessonID, input.Artifact)
	if err != nil {
		if errors.Is(err, service.ErrDesignLessonNotFound) {
			return c.Status(404).JSON(fiber.Map{"message": err.Error()})
		}
		if errors.Is(err, service.ErrCourseLockedForReview) {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": CourseLockedCode,
				"message": "Khoá học đang chờ duyệt nên chưa thể lưu thêm nội dung. Hãy rút yêu cầu duyệt hoặc chờ duyệt xong rồi lưu lại."})
		}
		if handled, sendErr := respondIfKnownError(c, err); handled {
			return sendErr
		}
		log.Printf("[ERROR] open-design save lesson=%s kind=%s: %v", lessonID, input.Artifact.Kind, err)
		return c.Status(500).JSON(fiber.Map{"code": "ERR_STUDIO_SAVE_FAILED", "message": "Không lưu được vào bài giảng. Vui lòng thử lại."})
	}
	return c.JSON(fiber.Map{"data": result})
}
