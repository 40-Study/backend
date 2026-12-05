package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// OrgStudentHandler: học viên của tổ chức (/organizations/:organization_id/students...). Quyền: cổng RequireOrgAnyPermission
// ở route + kiểm lại ở service (orgAllows).
type OrgStudentHandler struct {
	svc *service.OrgStudentService
}

func NewOrgStudentHandler(svc *service.OrgStudentService) *OrgStudentHandler {
	return &OrgStudentHandler{svc: svc}
}

// orgStudentCaller: user đăng nhập + tổ chức trên URL. ok=false: đã ghi response.
func orgStudentCaller(c *fiber.Ctx) (userID, orgID uuid.UUID, ok bool, resp error) {
	userID, authed := getAuthUserID(c)
	if !authed {
		return uuid.Nil, uuid.Nil, false, insightUnauthorized(c)
	}
	orgID, ok, resp = pathUUID(c, "organization_id", "ID tổ chức không hợp lệ.")
	if ok && orgID == uuid.Nil {
		return uuid.Nil, uuid.Nil, false, invalidIDResponse(c, "ID tổ chức không hợp lệ.")
	}
	return userID, orgID, ok, resp
}

// ListStudents GET /organizations/:organization_id/students?q=&class_id=&alert_level=&sort=&order=&page=&page_size=
func (h *OrgStudentHandler) ListStudents(c *fiber.Ctx) error {
	userID, orgID, ok, resp := orgStudentCaller(c)
	if !ok {
		return resp
	}
	classID, ok, resp := optionalUUIDQuery(c, "class_id", "ID lớp học không hợp lệ.")
	if !ok {
		return resp
	}
	out, err := h.svc.ListStudents(c.Context(), userID, orgID, service.OrgStudentFilter{Query: c.Query("q"), ClassID: classID,
		AlertLevel: c.Query("alert_level"), Sort: c.Query("sort"), Order: c.Query("order"),
		Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 20)})
	return insightOK(c, out, err)
}

// ListClasses GET /organizations/:organization_id/students/classes
func (h *OrgStudentHandler) ListClasses(c *fiber.Ctx) error {
	userID, orgID, ok, resp := orgStudentCaller(c)
	if !ok {
		return resp
	}
	out, err := h.svc.ListClasses(c.Context(), userID, orgID)
	return insightOK(c, out, err)
}

// GetProfile GET /organizations/:organization_id/students/:studentId — tổng quan hồ sơ học viên trong tổ chức.
func (h *OrgStudentHandler) GetProfile(c *fiber.Ctx) error {
	userID, orgID, ok, resp := orgStudentCaller(c)
	if !ok {
		return resp
	}
	studentID, ok, resp := pathUUID(c, "studentId", "ID học viên không hợp lệ.")
	if !ok {
		return resp
	}
	out, err := h.svc.GetProfile(c.Context(), userID, orgID, studentID)
	return insightOK(c, out, err)
}
