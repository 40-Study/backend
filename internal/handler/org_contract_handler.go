package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

// OrgContractHandler: /api/organizations/:organization_id/contracts.
type OrgContractHandler struct {
	orgStaffBase
	svc *service.OrgContractService
}

func NewOrgContractHandler(svc *service.OrgContractService, permChecker *middleware.PermissionChecker) *OrgContractHandler {
	return &OrgContractHandler{orgStaffBase: orgStaffBase{permChecker: permChecker}, svc: svc}
}

// listQuery đọc bộ lọc danh sách; ok=false nghĩa là đã ghi 400.
func contractListQuery(c *fiber.Ctx) (service.OrgContractListQuery, bool, error) {
	staffID, ok, resp := optionalUUIDQuery(c, "staff_profile_id", "ID hồ sơ nhân sự không hợp lệ.")
	if !ok {
		return service.OrgContractListQuery{}, false, resp
	}
	return service.OrgContractListQuery{
		StaffProfileID: staffID, Status: c.Query("status"), ContractType: c.Query("contract_type"), Expiry: c.Query("expiry"),
		Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 20),
	}, true, nil
}

// List GET /organizations/:organization_id/contracts?staff_profile_id=&status=&contract_type=&expiry=expiring_soon|expired
func (h *OrgContractHandler) List(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	q, ok, resp := contractListQuery(c)
	if !ok {
		return resp
	}
	out, err := h.svc.List(c.Context(), actor, orgID, q)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// ListMine GET /organizations/:organization_id/contracts/me — hợp đồng của chính người gọi.
func (h *OrgContractHandler) ListMine(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	q, ok, resp := contractListQuery(c)
	if !ok {
		return resp
	}
	out, err := h.svc.ListMine(c.Context(), actor, orgID, q)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Summary GET /organizations/:organization_id/contracts/summary
func (h *OrgContractHandler) Summary(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	out, err := h.svc.Summary(c.Context(), actor, orgID)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// withID: đọc actor, org và :id; ok=false nghĩa là đã ghi response.
func (h *OrgContractHandler) withID(c *fiber.Ctx) (service.OrgActor, uuid.UUID, uuid.UUID, bool, error) {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return actor, orgID, uuid.Nil, false, nil
	}
	id, ok, resp := pathUUID(c, "id", "ID hợp đồng không hợp lệ.")
	return actor, orgID, id, ok, resp
}

// Get GET /organizations/:organization_id/contracts/:id
func (h *OrgContractHandler) Get(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	out, err := h.svc.Get(c.Context(), actor, orgID, id)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Create POST /organizations/:organization_id/contracts
func (h *OrgContractHandler) Create(c *fiber.Ctx) error {
	actor, orgID, ok := h.begin(c)
	if !ok {
		return nil
	}
	var req dto.OrgContractRequest
	if err := c.BodyParser(&req); err != nil {
		return orgBadBody(c)
	}
	out, err := h.svc.Create(c.Context(), actor, orgID, req)
	if err == nil {
		middleware.SetAuditTarget(c, out.ID.String())
	}
	return orgRespondData(c, fiber.StatusCreated, out, err)
}

// Update PUT /organizations/:organization_id/contracts/:id
func (h *OrgContractHandler) Update(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	var req dto.OrgContractRequest
	if err := c.BodyParser(&req); err != nil {
		return orgBadBody(c)
	}
	out, err := h.svc.Update(c.Context(), actor, orgID, id, req)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Terminate POST /organizations/:organization_id/contracts/:id/terminate
func (h *OrgContractHandler) Terminate(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	out, err := h.svc.Terminate(c.Context(), actor, orgID, id)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// Delete DELETE /organizations/:organization_id/contracts/:id
func (h *OrgContractHandler) Delete(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	return orgRespondData(c, fiber.StatusOK, fiber.Map{"id": id}, h.svc.Delete(c.Context(), actor, orgID, id))
}

// UploadFile POST /organizations/:organization_id/contracts/:id/file (multipart, trường "file")
func (h *OrgContractHandler) UploadFile(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	// Thiếu file không trả 400 ngay: service kiểm quyền trước, người lạ nhận 403 chứ không biết gì về form.
	file, _ := c.FormFile("file")
	out, err := h.svc.UploadFile(c.Context(), actor, orgID, id, file)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// DeleteFile DELETE /organizations/:organization_id/contracts/:id/file
func (h *OrgContractHandler) DeleteFile(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	out, err := h.svc.DeleteFile(c.Context(), actor, orgID, id)
	return orgRespondData(c, fiber.StatusOK, out, err)
}

// FileURL GET /organizations/:organization_id/contracts/:id/file-url — link tải ký sẵn, không cache.
func (h *OrgContractHandler) FileURL(c *fiber.Ctx) error {
	actor, orgID, id, ok, resp := h.withID(c)
	if !ok {
		return resp
	}
	out, err := h.svc.FileURL(c.Context(), actor, orgID, id)
	c.Set("Cache-Control", "no-store")
	return orgRespondData(c, fiber.StatusOK, out, err)
}
