package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// orgStaffBase: phần chung của ba handler nhân sự (hồ sơ, hợp đồng, bảng công): đọc người gọi + tổ chức trên URL.
// Quyền chi tiết kiểm ở service (router chỉ chặn sớm bằng RequireOrgAnyPermission cho route phía tổ chức).
type orgStaffBase struct{ permChecker *middleware.PermissionChecker }

// begin: ok=false nghĩa là đã ghi response (401 / 400).
func (b orgStaffBase) begin(c *fiber.Ctx) (service.OrgActor, uuid.UUID, bool) {
	userID, ok := getAuthUserID(c)
	if !ok {
		_ = insightUnauthorized(c)
		return service.OrgActor{}, uuid.Nil, false
	}
	orgID, err := uuid.Parse(c.Params("organization_id"))
	if err != nil {
		_ = invalidIDResponse(c, "ID tổ chức không hợp lệ.")
		return service.OrgActor{}, uuid.Nil, false
	}
	return service.OrgActor{UserID: userID, IsAdmin: isAdminActor(c, b.permChecker, userID)}, orgID, true
}

func orgBadBody(c *fiber.Ctx) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_BODY", "message": "Dữ liệu gửi lên không hợp lệ."})
}

// orgRespondData: lỗi nghiệp vụ -> status/code của lỗi; thành công -> {message, data} với status cho trước.
func orgRespondData(c *fiber.Ctx, status int, data any, err error) error {
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.Status(status).JSON(fiber.Map{"message": "success", "data": data})
}

// OrgStaffHandler: /api/organizations/:organization_id/staff.
type OrgStaffHandler struct {
	orgStaffBase
	svc *service.OrgStaffService
}

func NewOrgStaffHandler(svc *service.OrgStaffService, permChecker *middleware.PermissionChecker) *OrgStaffHandler {
	return &OrgStaffHandler{orgStaffBase: orgStaffBase{permChecker: permChecker}, svc: svc}
}

// List GET /organizations/:organization_id/staff?status=&department=&keyword=&page=&page_size=
func (h *OrgStaffHandler) List(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	out, err := h.svc.List(c.Context(), actor, orgID, c.Query("status"), c.Query("department"), c.Query("keyword"),
		c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Get GET /organizations/:organization_id/staff/:id
func (h *OrgStaffHandler) Get(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	id, ok, resp := pathUUID(c, "id", "ID hồ sơ nhân sự không hợp lệ.")
	if !ok {
		return resp
	}
	out, err := h.svc.Get(c.Context(), actor, orgID, id)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Create POST /organizations/:organization_id/staff
func (h *OrgStaffHandler) Create(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	var req dto.OrgStaffCreateRequest
	if err := c.BodyParser(&req); err != nil {
		return orgBadBody(c)
	}
	out, err := h.svc.Create(c.Context(), actor, orgID, req)
	if err == nil {
		middleware.SetAuditTarget(c, out.ID.String())
	}
	return orgRespondData(c, fiber.StatusCreated, out, err)
}

// Update PUT /organizations/:organization_id/staff/:id
func (h *OrgStaffHandler) Update(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	id, ok, resp := pathUUID(c, "id", "ID hồ sơ nhân sự không hợp lệ.")
	if !ok {
		return resp
	}
	var req dto.OrgStaffUpdateRequest
	if err := c.BodyParser(&req); err != nil {
		return orgBadBody(c)
	}
	out, err := h.svc.Update(c.Context(), actor, orgID, id, req)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Delete DELETE /organizations/:organization_id/staff/:id
func (h *OrgStaffHandler) Delete(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	id, ok, resp := pathUUID(c, "id", "ID hồ sơ nhân sự không hợp lệ.")
	if !ok {
		return resp
	}
	return orgRespondData(c, fiber.StatusOK, fiber.Map{"id": id}, h.svc.Delete(c.Context(), actor, orgID, id))
}
