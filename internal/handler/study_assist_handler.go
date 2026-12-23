package handler

import (
	"bufio"
	"context"
	"errors"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"io"
	"log"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"time"
)

type StudyAccess func(context.Context, service.StudyScope, uuid.UUID, bool, bool) (bool, error)
type StudyLessonResolver func(context.Context, service.StudyScope) string
type StudyAssistHandler struct {
	svc            *service.StudyAssistService
	access         StudyAccess
	permissions    *middleware.PermissionChecker
	lessonResolver StudyLessonResolver
	names          func(context.Context, []string) map[string]string
}

func (h *StudyAssistHandler) Document(c *fiber.Ctx) error {
	scope := service.StudyScope{LessonID: c.FormValue("lesson_id"), SessionID: c.FormValue("session_id")}
	if _, _, _, err := h.authorize(c, scope, false); err != nil {
		return studyError(c, err)
	}
	file, err := c.FormFile("file")
	if err != nil || file.Size > service.MaxTeachingFileBytes {
		return aiBadBody(c)
	}
	stream, err := file.Open()
	if err != nil {
		return aiBadBody(c)
	}
	defer stream.Close()
	raw, err := io.ReadAll(io.LimitReader(stream, service.MaxTeachingFileBytes+1))
	if err != nil {
		return aiBadBody(c)
	}
	doc, err := service.ExtractTeachingDocument(file.Filename, raw)
	if err != nil {
		return c.Status(400).JSON(fiber.Map{"message": service.ErrTeachingFile.Error()})
	}
	return c.JSON(fiber.Map{"data": doc})
}

func NewStudyAssistHandler(s *service.StudyAssistService, a StudyAccess, p *middleware.PermissionChecker) *StudyAssistHandler {
	return &StudyAssistHandler{svc: s, access: a, permissions: p}
}

func (h *StudyAssistHandler) WithLessonResolver(resolver StudyLessonResolver) *StudyAssistHandler {
	h.lessonResolver = resolver
	return h
}

func (h *StudyAssistHandler) WithNames(resolver func(context.Context, []string) map[string]string) *StudyAssistHandler {
	h.names = resolver
	return h
}
func (h *StudyAssistHandler) authorize(c *fiber.Ctx, scope service.StudyScope, generate bool) (key, user string, teacher bool, err error) {
	id, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || id == uuid.Nil {
		return "", "", false, &apperr.KnownError{Status: 401, Message: "Vui lòng đăng nhập.", Code: "ERR_UNAUTHORIZED"}
	}
	key, err = service.StudyScopeKey(scope, id)
	if err != nil {
		return
	}
	user = id.String()
	teacher, err = h.access(c.Context(), scope, id, isAdminActor(c, h.permissions, id), generate)
	return
}
func studyError(c *fiber.Ctx, e error) error { return respondAIError(c, e) }
func (h *StudyAssistHandler) Generate(c *fiber.Ctx) error {
	var in service.StudyGenerate
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, _, teacher, err := h.authorize(c, in.StudyScope, true)
	if err != nil {
		return studyError(c, err)
	}
	// Generate ghi bản chép lời + học liệu dùng chung cho cả lớp (SaveContext), nên chỉ giáo viên phụ trách
	// (hoặc admin) được gọi, giống SaveContext. Học sinh không ghi được ngữ cảnh của người khác.
	if !teacher {
		return studyError(c, apperr.ForbiddenCode("STUDY_TEACHER_ONLY", "Chỉ giáo viên phụ trách được tạo câu hỏi từ nội dung bài giảng."))
	}
	pool, err := h.svc.Generate(c.Context(), key, in)
	if err != nil {
		return studyError(c, err)
	}
	// Answers stay in Redis until submission. A teacher uses the same learner-safe response.
	return c.JSON(fiber.Map{"data": fiber.Map{"summary": pool.Summary, "is_teachable": pool.Teachable, "count": len(pool.Questions), "created_at": pool.CreatedAt}})
}

func (h *StudyAssistHandler) Transcribe(c *fiber.Ctx) error {
	scope := service.StudyScope{LessonID: c.FormValue("lesson_id"), SessionID: c.FormValue("session_id")}
	_, _, teacher, err := h.authorize(c, scope, true)
	if err != nil {
		return studyError(c, err)
	}
	if !teacher {
		return studyError(c, apperr.Forbidden("Chỉ giáo viên phụ trách được chép lời bài giảng."))
	}
	file, err := c.FormFile("audio")
	if err != nil || file.Size <= 0 || file.Size > 3<<20 {
		return aiBadBody(c)
	}
	opened, err := file.Open()
	if err != nil {
		return aiBadBody(c)
	}
	defer opened.Close()
	segments, err := h.svc.Transcribe(c.Context(), opened)
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"segments": segments}})
}
func (h *StudyAssistHandler) Next(c *fiber.Ctx) error {
	var in service.StudyScope
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, user, teacher, err := h.authorize(c, in, false)
	if err != nil {
		return studyError(c, err)
	}
	if teacher && in.SessionID != "" {
		return c.JSON(fiber.Map{"data": nil})
	}
	ticket, err := h.svc.Next(c.Context(), key, user, in.SessionID != "")
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(fiber.Map{"data": ticket, "server_time": time.Now().UTC()})
}
func (h *StudyAssistHandler) Answer(c *fiber.Ctx) error {
	var in struct {
		service.StudyScope
		TicketID string `json:"ticket_id"`
		Choice   *int   `json:"choice"`
	}
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, user, _, err := h.authorize(c, in.StudyScope, false)
	if err != nil {
		return studyError(c, err)
	}
	result, err := h.svc.Answer(c.Context(), key, user, in.TicketID, in.Choice)
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(fiber.Map{"data": result})
}
func (h *StudyAssistHandler) Report(c *fiber.Ctx) error {
	var in service.StudyScope
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, user, teacher, err := h.authorize(c, in, false)
	if err != nil {
		return studyError(c, err)
	}
	report, truncated, err := h.svc.ReportWithTruncation(c.Context(), key, user, teacher)
	if err != nil {
		return studyError(c, err)
	}
	if h.names != nil {
		ids := make([]string, 0, len(report))
		for _, row := range report {
			ids = append(ids, row.UserID)
		}
		names := h.names(c.Context(), ids)
		for i := range report {
			report[i].UserName = names[report[i].UserID]
		}
	}
	// truncated (chỉ có ý nghĩa với giáo viên): true khi danh sách học sinh bị cắt ở giới hạn đọc. Trường thêm vào cạnh
	// "data" nên client cũ đọc "data" như trước.
	return c.JSON(fiber.Map{"data": report, "truncated": truncated})
}

func (h *StudyAssistHandler) Observe(c *fiber.Ctx) error {
	var in service.StudyObservation
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, user, _, err := h.authorize(c, in.StudyScope, false)
	if err != nil {
		return studyError(c, err)
	}
	if err = h.svc.Observe(c.Context(), key, user, in); err != nil {
		return studyError(c, err)
	}
	return c.SendStatus(204)
}

func (h *StudyAssistHandler) Status(c *fiber.Ctx) error {
	var in service.StudyScope
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, user, _, err := h.authorize(c, in, false)
	if err != nil {
		return studyError(c, err)
	}
	pool, ticket, err := h.svc.Status(c.Context(), key, user)
	if err != nil {
		return studyError(c, err)
	}
	lessonID := in.LessonID
	if lessonID == "" && h.lessonResolver != nil {
		lessonID = h.lessonResolver(c.Context(), in)
	}
	ctxInfo := h.svc.ContextInfo(c.Context(), key)
	return c.JSON(fiber.Map{"data": fiber.Map{
		"pool":        pool,
		"ticket":      ticket,
		"server_time": time.Now().UTC(),
		"lesson_id":   lessonID,
		"context":     ctxInfo,
	}})
}

// SaveContext handles POST /api/study-assist/context — giáo viên đồng bộ lời giảng live + học liệu cho AI hỏi đáp.
func (h *StudyAssistHandler) SaveContext(c *fiber.Ctx) error {
	var in service.StudyContextUpdate
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, _, teacher, err := h.authorize(c, in.StudyScope, true)
	if err != nil {
		return studyError(c, err)
	}
	// Ngữ cảnh bài giảng dùng chung cho cả lớp (bài video: study:vod:<lesson>:context) nên chỉ giáo viên phụ trách
	// được ghi; học sinh đã ghi danh qua được authorize nhưng không được ghi đè lời giảng của cả lớp.
	if !teacher {
		return studyError(c, apperr.ForbiddenCode("STUDY_TEACHER_ONLY", "Chỉ giáo viên phụ trách được cập nhật nội dung bài giảng."))
	}
	info, err := h.svc.SaveContext(c.Context(), key, in)
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(fiber.Map{"data": info})
}

// AskStream handles POST /api/study-assist/ask/stream (SSE) — hỏi đáp AI bám sát nội dung giáo viên đang giảng.
func (h *StudyAssistHandler) AskStream(c *fiber.Ctx) error {
	var in service.StudyAskRequest
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	key, _, teacher, err := h.authorize(c, in.StudyScope, false)
	if err != nil {
		return studyError(c, err)
	}
	in.Teacher = teacher // chỉ giảng viên phụ trách buổi live mới được agent có tool (giao bài, xem lớp)
	userID, _ := c.Locals("user_id").(uuid.UUID)
	stream, sessionID, cancel, err := h.svc.OpenAskStream(key, userID, aiActiveRole(c), in)
	if err != nil {
		return studyError(c, err)
	}
	first, err := stream.RecvEvent()
	if err != nil && !errors.Is(err, io.EOF) {
		cancel()
		log.Printf("[StudyAssist] live ask first event: %v", err)
		return studyError(c, service.ErrAIUnavailable)
	}
	c.Set(fiber.HeaderContentType, "text/event-stream; charset=utf-8")
	c.Set(fiber.HeaderCacheControl, "no-cache")
	c.Set(fiber.HeaderConnection, "keep-alive")
	c.Set("X-Accel-Buffering", "no")
	c.Set("X-AI-Session-Id", sessionID)
	c.Context().SetBodyStreamWriter(func(w *bufio.Writer) {
		defer cancel()
		pumpRichChatStream(w, stream, first, sessionID)
	})
	return nil
}
