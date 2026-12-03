package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// StudyInterventionHandler serves the 2-minute intervention quiz and the persisted session analytics under
// /api/study-assist. Responses carry their fields at the top level (the web contract) and mirrored under "data" like
// the other study-assist routes.
type StudyInterventionHandler struct {
	svc         *service.StudySessionAnalyticsService
	permissions *middleware.PermissionChecker
}

func NewStudyInterventionHandler(s *service.StudySessionAnalyticsService, p *middleware.PermissionChecker) *StudyInterventionHandler {
	return &StudyInterventionHandler{svc: s, permissions: p}
}

func (h *StudyInterventionHandler) actor(c *fiber.Ctx) (uuid.UUID, bool, error) {
	id, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false, &apperr.KnownError{Status: 401, Message: "Vui lòng đăng nhập.", Code: "ERR_UNAUTHORIZED"}
	}
	return id, isAdminActor(c, h.permissions, id), nil
}

// Trigger handles POST /api/study-assist/intervention/trigger: 200 {quiz_set}, 204 nothing to show, 409 a set is open.
func (h *StudyInterventionHandler) Trigger(c *fiber.Ctx) error {
	var in service.InterventionTriggerRequest
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	id, admin, err := h.actor(c)
	if err != nil {
		return studyError(c, err)
	}
	set, err := h.svc.TriggerIntervention(c.Context(), id, admin, in)
	if err != nil {
		return studyError(c, err)
	}
	if set == nil {
		return c.SendStatus(fiber.StatusNoContent)
	}
	return c.JSON(fiber.Map{"quiz_set": set, "data": fiber.Map{"quiz_set": set}})
}

// Submit handles POST /api/study-assist/intervention/submit.
func (h *StudyInterventionHandler) Submit(c *fiber.Ctx) error {
	var in service.InterventionSubmitRequest
	if c.BodyParser(&in) != nil {
		return aiBadBody(c)
	}
	id, _, err := h.actor(c)
	if err != nil {
		return studyError(c, err)
	}
	res, err := h.svc.SubmitIntervention(c.Context(), id, in)
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(struct {
		*service.InterventionSubmitResult
		Data *service.InterventionSubmitResult `json:"data"`
	}{res, res})
}

// Analytics handles GET /api/study-assist/session-analytics?lesson_id|session_id[&user_id].
func (h *StudyInterventionHandler) Analytics(c *fiber.Ctx) error {
	scope := service.StudyScope{LessonID: c.Query("lesson_id"), SessionID: c.Query("session_id")}
	id, admin, err := h.actor(c)
	if err != nil {
		return studyError(c, err)
	}
	target := id
	if raw := c.Query("user_id"); raw != "" {
		if target, err = uuid.Parse(raw); err != nil {
			return aiBadBody(c)
		}
	}
	res, err := h.svc.GetAnalytics(c.Context(), scope, id, admin, target)
	if err != nil {
		return studyError(c, err)
	}
	return c.JSON(struct {
		*service.SessionAnalytics
		Data *service.SessionAnalytics `json:"data"`
	}{res, res})
}
