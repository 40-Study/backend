package handler

import (
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

const sessionEvalInternalError = "Không xử lý được báo cáo đánh giá buổi học. Vui lòng thử lại."

type SessionEvaluationHandler struct {
	svc         *service.SessionEvaluationService
	permChecker *middleware.PermissionChecker
}

func NewSessionEvaluationHandler(svc *service.SessionEvaluationService, permChecker *middleware.PermissionChecker) *SessionEvaluationHandler {
	return &SessionEvaluationHandler{svc: svc, permChecker: permChecker}
}

func parseEvalFilter(c *fiber.Ctx) repository.SessionEvaluationFilter {
	page, _ := strconv.Atoi(c.Query("page", "1"))
	pageSize, _ := strconv.Atoi(c.Query("page_size", "15"))
	return repository.SessionEvaluationFilter{
		SourceType: c.Query("source_type"),
		Band:       c.Query("band"),
		Search:     c.Query("search"),
		Page:       page,
		PageSize:   pageSize,
	}
}

// ===== Parent routes =====

// ListForParent GET /parent/children/:id/session-evaluations
func (h *SessionEvaluationHandler) ListForParent(c *fiber.Ctx) error {
	parentID, childID, resp, ok := childParams(c)
	if !ok {
		return resp
	}
	out, err := h.svc.ListForParent(c.Context(), parentID, childID, parseEvalFilter(c))
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// GetForParent GET /parent/children/:id/session-evaluations/:evalId
func (h *SessionEvaluationHandler) GetForParent(c *fiber.Ctx) error {
	parentID, childID, resp, ok := childParams(c)
	if !ok {
		return resp
	}
	evalID, err := uuid.Parse(c.Params("evalId"))
	if err != nil {
		return invalidIDResponse(c, "ID báo cáo đánh giá không hợp lệ.")
	}
	out, err := h.svc.GetForParent(c.Context(), parentID, childID, evalID)
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// SaveParentNote POST /parent/children/:id/session-evaluations/:evalId/note
func (h *SessionEvaluationHandler) SaveParentNote(c *fiber.Ctx) error {
	parentID, childID, resp, ok := childParams(c)
	if !ok {
		return resp
	}
	evalID, err := uuid.Parse(c.Params("evalId"))
	if err != nil {
		return invalidIDResponse(c, "ID báo cáo đánh giá không hợp lệ.")
	}
	var req dto.SaveParentEvaluationNoteDTO
	if err := c.BodyParser(&req); err != nil {
		return learningInvalidBody(c)
	}
	out, err := h.svc.SaveParentNote(c.Context(), parentID, childID, evalID, req.Note)
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// RegenerateForParent POST /parent/children/:id/session-evaluations/:evalId/regenerate
func (h *SessionEvaluationHandler) RegenerateForParent(c *fiber.Ctx) error {
	parentID, childID, resp, ok := childParams(c)
	if !ok {
		return resp
	}
	evalID, err := uuid.Parse(c.Params("evalId"))
	if err != nil {
		return invalidIDResponse(c, "ID báo cáo đánh giá không hợp lệ.")
	}
	out, err := h.svc.RegenerateForParent(c.Context(), parentID, childID, evalID)
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// ===== Student / Trigger routes =====

// ListForStudent GET /me/session-evaluations
func (h *SessionEvaluationHandler) ListForStudent(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return learningUnauthorized(c)
	}
	out, err := h.svc.ListForStudent(c.Context(), userID, parseEvalFilter(c))
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// GetForStudent GET /me/session-evaluations/:evalId
func (h *SessionEvaluationHandler) GetForStudent(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return learningUnauthorized(c)
	}
	evalID, err := uuid.Parse(c.Params("evalId"))
	if err != nil {
		return invalidIDResponse(c, "ID báo cáo đánh giá không hợp lệ.")
	}
	out, err := h.svc.GetForStudent(c.Context(), userID, evalID)
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// EvaluateVideoSession POST /learning-sessions/:id/evaluate
func (h *SessionEvaluationHandler) EvaluateVideoSession(c *fiber.Ctx) error {
	userID, sessionID, resp, ok := h.sessionParams(c)
	if !ok {
		return resp
	}
	out, err := h.svc.EvaluateVideoForOwner(c.Context(), sessionID, userID)
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// EvaluateLiveSession POST /livestreams/:id/evaluate
func (h *SessionEvaluationHandler) EvaluateLiveSession(c *fiber.Ctx) error {
	userID, liveID, resp, ok := h.sessionParams(c)
	if !ok {
		return resp
	}
	out, err := h.svc.EvaluateLiveByActor(c.Context(), liveID, userID, isAdminActor(c, h.permChecker, userID))
	if err != nil {
		return RespondServiceError(c, err, sessionEvalInternalError)
	}
	return c.JSON(fiber.Map{"message": "success", "data": fiber.Map{"evaluations": out, "count": len(out)}})
}

func (h *SessionEvaluationHandler) sessionParams(c *fiber.Ctx) (userID, sessionID uuid.UUID, resp error, ok bool) {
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
