package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// ListForOrg GET /api/organizations/:organization_id/leave-requests?class_id=&status=&page=&page_size=
// Đã qua RequireOrgAnyPermission(organization_id, ORG_LEAVE_APPROVE); service kiểm lại quyền theo tổ chức trên URL.
func (h *TeacherLeaveReviewHandler) ListForOrg(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	orgID, err := uuid.Parse(c.Params("organization_id"))
	if err != nil || orgID == uuid.Nil {
		return invalidIDResponse(c, "Mã tổ chức không hợp lệ")
	}
	var classID *uuid.UUID
	if raw := c.Query("class_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalidIDResponse(c, "ID lớp học không hợp lệ.")
		}
		classID = &id
	}
	out, err := h.svc.ListForOrg(c.Context(), userID, isAdminActor(c, h.permChecker, userID), orgID, classID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}
