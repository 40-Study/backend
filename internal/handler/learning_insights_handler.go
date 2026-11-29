package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// ChildFocus GET /parent/children/:id/focus?period=week|month
func (h *LearningSessionHandler) ChildFocus(c *fiber.Ctx) error {
	parentID, childID, resp, ok := childParams(c)
	if !ok {
		return resp
	}
	out, err := h.svc.ChildFocusSeries(c.Context(), parentID, childID, c.Query("period"))
	if err != nil {
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// ChildAIReport GET /parent/children/:id/ai-report?period=week|month — rule-based (source="rule_based").
func (h *LearningSessionHandler) ChildAIReport(c *fiber.Ctx) error {
	parentID, childID, resp, ok := childParams(c)
	if !ok {
		return resp
	}
	out, err := h.svc.ChildAIReport(c.Context(), parentID, childID, c.Query("period"))
	if err != nil {
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

func childParams(c *fiber.Ctx) (parentID, childID uuid.UUID, resp error, ok bool) {
	parentID, isUser := c.Locals("user_id").(uuid.UUID)
	if !isUser || parentID == uuid.Nil {
		return uuid.Nil, uuid.Nil, learningUnauthorized(c), false
	}
	childID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, uuid.Nil, invalidIDResponse(c, "ID học sinh không hợp lệ."), false
	}
	return parentID, childID, nil, true
}

// RewindHeatmap GET /teacher/courses/:courseId/rewind-heatmap?lesson_id=
func (h *LearningSessionHandler) RewindHeatmap(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return learningUnauthorized(c)
	}
	courseID, err := uuid.Parse(c.Params("courseId"))
	if err != nil {
		return invalidIDResponse(c, "ID khoá học không hợp lệ.")
	}
	lessonID, err := uuid.Parse(c.Query("lesson_id"))
	if err != nil {
		return invalidIDResponse(c, "lesson_id không hợp lệ hoặc bị thiếu.")
	}
	out, err := h.svc.LessonRewindHeatmap(c.Context(), courseID, lessonID, userID, isAdminActor(c, h.permChecker, userID))
	if err != nil {
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// QuizQuestionStatsHandler: GET /quizzes/:id/question-stats. Lỗi quyền ánh xạ GIỐNG GET /quizzes/:id/statistics.
type QuizQuestionStatsHandler struct {
	svc         *service.QuizQuestionStatsService
	permChecker *middleware.PermissionChecker
}

func NewQuizQuestionStatsHandler(svc *service.QuizQuestionStatsService, permChecker *middleware.PermissionChecker) *QuizQuestionStatsHandler {
	return &QuizQuestionStatsHandler{svc: svc, permChecker: permChecker}
}

func (h *QuizQuestionStatsHandler) GetQuestionStats(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return learningUnauthorized(c)
	}
	quizID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return invalidIDResponse(c, "ID quiz không hợp lệ.")
	}
	out, err := h.svc.GetQuestionStats(c.Context(), quizID, userID, isAdminActor(c, h.permChecker, userID))
	if err != nil {
		if resp, handled := respondQuizGateError(c, err); handled {
			return resp
		}
		if errors.Is(err, service.ErrQuizResultsNotFound) {
			return notFoundResponse(c, "Không tìm thấy quiz.")
		}
		return RespondServiceError(c, err, learningInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}
