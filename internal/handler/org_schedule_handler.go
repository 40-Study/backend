package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

// OrgScheduleHandler (ORG-1.7): lịch tổng của tổ chức. Tổ chức lấy từ URL (đã qua RequireOrgAnyPermission), không từ query.
type OrgScheduleHandler struct {
	svc *service.OrgScheduleService
}

func NewOrgScheduleHandler(svc *service.OrgScheduleService) *OrgScheduleHandler {
	return &OrgScheduleHandler{svc: svc}
}

// orgOptionalUUIDQuery: query tuỳ chọn là UUID; vắng = nil, sai định dạng = lỗi 400.
func orgOptionalUUIDQuery(c *fiber.Ctx, name string) (*uuid.UUID, error) {
	raw := c.Query(name)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		return nil, apperr.BadRequest("Bộ lọc " + name + " không hợp lệ")
	}
	return &id, nil
}

// List GET /api/organizations/:organization_id/schedule?from=&to=&teacher_id=&room_id=&branch_id=&class_id=
func (h *OrgScheduleHandler) List(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	var f service.OrgScheduleFilter
	for name, dst := range map[string]**uuid.UUID{
		"teacher_id": &f.TeacherID, "room_id": &f.RoomID, "branch_id": &f.BranchID, "class_id": &f.ClassID,
	} {
		id, err := orgOptionalUUIDQuery(c, name)
		if err != nil {
			return RespondServiceError(c, err, "Bộ lọc lịch không hợp lệ")
		}
		*dst = id
	}
	out, err := h.svc.List(c.UserContext(), orgID, c.Query("from"), c.Query("to"), f)
	if err != nil {
		return RespondServiceError(c, err, "Không tải được lịch tổng của tổ chức")
	}
	return c.JSON(fiber.Map{"message": "success", "data": out})
}

// Teachers GET /api/organizations/:organization_id/teachers?keyword= — giảng viên là thành viên active của tổ chức (id, tên).
func (h *OrgScheduleHandler) Teachers(c *fiber.Ctx) error {
	orgID, ok, err := orgIDParam(c)
	if !ok {
		return err
	}
	out, err := h.svc.Teachers(c.UserContext(), orgID, c.Query("keyword"))
	if err != nil {
		return RespondServiceError(c, err, "Không tải được danh sách giảng viên của tổ chức")
	}
	return c.JSON(fiber.Map{"message": "success", "data": fiber.Map{"teachers": out}})
}
