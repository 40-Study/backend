package handler

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// OrgTimesheetHandler: /api/organizations/:organization_id/timesheets. Tháng trên URL là "YYYY-MM".
type OrgTimesheetHandler struct {
	orgTimesheetBase
	svc *service.OrgTimesheetService
}

func NewOrgTimesheetHandler(svc *service.OrgTimesheetService, permChecker *middleware.PermissionChecker) *OrgTimesheetHandler {
	return &OrgTimesheetHandler{orgTimesheetBase: orgTimesheetBase{permChecker: permChecker}, svc: svc}
}

// MyOrganizations GET /me/timesheet-organizations/:month.
func (h *OrgTimesheetHandler) MyOrganizations(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return insightUnauthorized(c)
	}
	items, err := h.svc.MyOrganizations(c.Context(), userID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, fiber.Map{"items": items}, err)
}

// ListMonth GET /organizations/:organization_id/timesheets/:month
func (h *OrgTimesheetHandler) ListMonth(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	out, err := h.svc.ListMonth(c.Context(), actor, orgID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Generate POST /organizations/:organization_id/timesheets/:month/generate
func (h *OrgTimesheetHandler) Generate(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	out, err := h.svc.Generate(c.Context(), actor, orgID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Sessions GET /organizations/:organization_id/timesheets/:month/teachers/:teacherId/sessions
func (h *OrgTimesheetHandler) Sessions(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	teacherID, ok, resp := pathUUID(c, "teacherId", "ID giảng viên không hợp lệ.")
	if !ok {
		return resp
	}
	out, err := h.svc.Sessions(c.Context(), actor, orgID, teacherID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, fiber.Map{"items": out}, err)
}

// Approve POST /organizations/:organization_id/timesheets/:month/teachers/:teacherId/approve
func (h *OrgTimesheetHandler) Approve(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	teacherID, ok, resp := pathUUID(c, "teacherId", "ID giảng viên không hợp lệ.")
	if !ok {
		return resp
	}
	middleware.SetAuditMeta(c, map[string]any{"month": c.Params("month"), "scope": "teacher"})
	out, err := h.svc.Approve(c.Context(), actor, orgID, teacherID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// LockMonth POST /organizations/:organization_id/timesheets/:month/lock
func (h *OrgTimesheetHandler) LockMonth(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	middleware.SetAuditMeta(c, map[string]any{"month": c.Params("month"), "scope": "month_lock"})
	out, err := h.svc.LockMonth(c.Context(), actor, orgID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// My GET /organizations/:organization_id/timesheets/me/:month — bảng công của chính người gọi.
func (h *OrgTimesheetHandler) My(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	out, err := h.svc.My(c.Context(), actor, orgID, c.Params("month"))
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Confirm POST /organizations/:organization_id/timesheets/me/:month/confirm — giảng viên xác nhận bảng công của mình.
func (h *OrgTimesheetHandler) Confirm(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	middleware.SetAuditMeta(c, map[string]any{"month": c.Params("month")})
	out, err := h.svc.Confirm(c.Context(), actor, orgID, c.Params("month"))
	if err == nil {
		middleware.SetAuditOrganization(c, orgID)
	}
	return orgRespondData(c, fiber.StatusOK, out, err)
}
