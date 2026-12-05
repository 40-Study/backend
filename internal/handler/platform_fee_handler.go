package handler

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// PlatformFeeHandler — phí sàn theo kỳ: API của giảng viên / chủ trung tâm (/platform-fee/*) và của admin
// (/admin/platform-fee/*). Mọi lỗi nghiệp vụ là apperr.KnownError nên trả qua RespondServiceError.
type PlatformFeeHandler struct {
	svc *service.PlatformFeeService
}

func NewPlatformFeeHandler(svc *service.PlatformFeeService) *PlatformFeeHandler {
	return &PlatformFeeHandler{svc: svc}
}

const platformFeeGenericError = "Không xử lý được yêu cầu phí sàn, vui lòng thử lại."

// owner: đối tác đang thao tác. Vai TEACHER -> giảng viên; vai khác -> tổ chức đang chọn, chỉ khi
// middleware.PlatformFeeOrgAccess đã kiểm quyền phí sàn của org role (Locals PlatformFeeOrgLocal).
func (h *PlatformFeeHandler) owner(c *fiber.Ctx) (service.PlatformFeeOwner, uuid.UUID, error) {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return service.PlatformFeeOwner{}, uuid.Nil, fiber.ErrUnauthorized
	}
	role, _ := c.Locals("active_role").(string)
	var orgID *uuid.UUID
	if id, ok := c.Locals(middleware.PlatformFeeOrgLocal).(uuid.UUID); ok {
		orgID = &id
	}
	owner, err := service.ResolvePlatformFeeOwner(role, userID, orgID)
	return owner, userID, err
}

func (h *PlatformFeeHandler) fail(c *fiber.Ctx, err error) error {
	if err == fiber.ErrUnauthorized {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Unauthorized"})
	}
	return RespondServiceError(c, err, platformFeeGenericError)
}

// platformFeeBody đọc + validate body. ok=false: đã trả 400, handler trả err (kết quả gửi response).
func platformFeeBody[T any](c *fiber.Ctx, req *T) (bool, error) {
	if err := c.BodyParser(req); err != nil {
		return false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Dữ liệu gửi lên không hợp lệ."})
	}
	if errs := utils.ValidateStruct(*req); len(errs) > 0 {
		return false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Dữ liệu gửi lên không hợp lệ.", "errors": errs})
	}
	return true, nil
}

func platformFeePathID(c *fiber.Ctx, name, what string) (uuid.UUID, bool, error) {
	id, err := uuid.Parse(c.Params(name))
	if err != nil {
		return uuid.Nil, false, invalidIDResponse(c, what+" không hợp lệ.")
	}
	return id, true, nil
}

// ===== Đối tác =====

// GET /platform-fee/me
func (h *PlatformFeeHandler) My(c *fiber.Ctx) error {
	owner, _, err := h.owner(c)
	if err != nil {
		return h.fail(c, err)
	}
	out, err := h.svc.My(c.Context(), owner)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// GET /platform-fee/tiers — các mức phí đang mở cho loại đối tác của người gọi (xem trước khi được gán).
func (h *PlatformFeeHandler) MyTiers(c *fiber.Ctx) error {
	owner, _, err := h.owner(c)
	if err != nil {
		return h.fail(c, err)
	}
	out, err := h.svc.AvailableTiers(c.Context(), owner)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// GET /platform-fee/invoices?status=&page=&page_size=
func (h *PlatformFeeHandler) MyInvoices(c *fiber.Ctx) error {
	owner, _, err := h.owner(c)
	if err != nil {
		return h.fail(c, err)
	}
	out, err := h.svc.MyInvoices(c.Context(), owner, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /platform-fee/invoices {period}
func (h *PlatformFeeHandler) CreateInvoice(c *fiber.Ctx) error {
	owner, userID, err := h.owner(c)
	if err != nil {
		return h.fail(c, err)
	}
	var req dto.PlatformFeeCreateInvoiceRequest
	if ok, err := platformFeeBody(c, &req); !ok {
		return err
	}
	out, err := h.svc.CreateInvoice(c.Context(), owner, userID, req.Period)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": out})
}

// GET /platform-fee/invoices/:id
func (h *PlatformFeeHandler) MyInvoice(c *fiber.Ctx) error {
	owner, _, err := h.owner(c)
	if err != nil {
		return h.fail(c, err)
	}
	id, ok, err := platformFeePathID(c, "id", "Mã hoá đơn")
	if !ok {
		return err
	}
	out, err := h.svc.GetMyInvoice(c.Context(), owner, id)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /platform-fee/invoices/:id/verify — đối chiếu ngân hàng; chưa thấy tiền thì trả hoá đơn PENDING (200).
func (h *PlatformFeeHandler) VerifyMyInvoice(c *fiber.Ctx) error {
	owner, _, err := h.owner(c)
	if err != nil {
		return h.fail(c, err)
	}
	id, ok, err := platformFeePathID(c, "id", "Mã hoá đơn")
	if !ok {
		return err
	}
	out, err := h.svc.VerifyMyInvoice(c.Context(), owner, id)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// ===== Admin =====

// GET /admin/platform-fee/tiers?target=&active=true
func (h *PlatformFeeHandler) AdminListTiers(c *fiber.Ctx) error {
	out, err := h.svc.ListTiers(c.Context(), c.Query("target"), c.QueryBool("active", false))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /admin/platform-fee/tiers
func (h *PlatformFeeHandler) AdminCreateTier(c *fiber.Ctx) error {
	var req dto.PlatformFeeTierRequest
	if ok, err := platformFeeBody(c, &req); !ok {
		return err
	}
	out, err := h.svc.CreateTier(c.Context(), req)
	if err != nil {
		return h.fail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"data": out})
}

// PUT /admin/platform-fee/tiers/:id
func (h *PlatformFeeHandler) AdminUpdateTier(c *fiber.Ctx) error {
	id, ok, err := platformFeePathID(c, "id", "Mã mức phí")
	if !ok {
		return err
	}
	var req dto.PlatformFeeTierRequest
	if ok, err := platformFeeBody(c, &req); !ok {
		return err
	}
	out, err := h.svc.UpdateTier(c.Context(), id, req)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// DELETE /admin/platform-fee/tiers/:id
func (h *PlatformFeeHandler) AdminDeleteTier(c *fiber.Ctx) error {
	id, ok, err := platformFeePathID(c, "id", "Mã mức phí")
	if !ok {
		return err
	}
	if err := h.svc.DeleteTier(c.Context(), id); err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"message": "Đã xoá mức phí."})
}

// GET /admin/platform-fee/owners?type=TEACHER|ORG&q=
func (h *PlatformFeeHandler) AdminSearchOwners(c *fiber.Ctx) error {
	out, err := h.svc.SearchOwners(c.Context(), c.Query("type"), c.Query("q"))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// GET /admin/platform-fee/subscriptions?owner_type=&state=active|expiring|expired&within_days=30&page=&page_size=
func (h *PlatformFeeHandler) AdminListSubscriptions(c *fiber.Ctx) error {
	state := c.Query("state")
	if state != "" && state != "active" && state != "expiring" && state != "expired" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "state phải là active, expiring hoặc expired."})
	}
	ownerType := c.Query("owner_type")
	if ownerType != "" && ownerType != model.PlatformFeeTargetTeacher && ownerType != model.PlatformFeeTargetOrg {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "owner_type phải là TEACHER hoặc ORG."})
	}
	out, err := h.svc.ListSubscriptions(c.Context(), ownerType, state, c.QueryInt("within_days", 30), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /admin/platform-fee/subscriptions — gán / đổi mức phí cho giảng viên hoặc tổ chức.
func (h *PlatformFeeHandler) AdminAssign(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return h.fail(c, fiber.ErrUnauthorized)
	}
	var req dto.PlatformFeeAssignRequest
	if ok, err := platformFeeBody(c, &req); !ok {
		return err
	}
	out, err := h.svc.Assign(c.Context(), userID, req)
	if err != nil {
		return h.fail(c, err)
	}
	meta := map[string]any{"owner_type": req.OwnerType, "tier_id": req.TierID.String(), "paid_until": out.PaidUntil,
		"force_short_notice": req.ForceShortNotice}
	middleware.SetAuditMeta(c, meta)
	middleware.SetAuditTarget(c, out.ID.String())
	return c.JSON(fiber.Map{"data": out})
}

// GET /admin/platform-fee/payment-reviews — khoản chuyển cần đối soát (status OPEN | RESOLVED, rỗng = tất cả).
func (h *PlatformFeeHandler) AdminListPaymentReviews(c *fiber.Ctx) error {
	out, err := h.svc.ListPaymentReviews(c.Context(), strings.ToUpper(c.Query("status")), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /admin/platform-fee/payment-reviews/:id/resolve — EXTEND (ghi nhận hoá đơn, cộng hạn) hoặc REFUND (đã hoàn tiền).
func (h *PlatformFeeHandler) AdminResolvePaymentReview(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return h.fail(c, fiber.ErrUnauthorized)
	}
	id, ok, err := platformFeePathID(c, "id", "Mã khoản đối soát")
	if !ok {
		return err
	}
	var req dto.PlatformFeeResolveReviewRequest
	if ok, err := platformFeeBody(c, &req); !ok {
		return err
	}
	out, err := h.svc.ResolvePaymentReview(c.Context(), userID, id, req)
	if err != nil {
		return h.fail(c, err)
	}
	middleware.SetAuditMeta(c, map[string]any{"action": req.Action, "invoice_id": out.InvoiceID.String(), "amount": out.Amount.String()})
	return c.JSON(fiber.Map{"data": out})
}

// DELETE /admin/platform-fee/subscriptions/:id — bỏ áp phí sàn cho đối tác.
func (h *PlatformFeeHandler) AdminUnassign(c *fiber.Ctx) error {
	id, ok, err := platformFeePathID(c, "id", "Mã đăng ký")
	if !ok {
		return err
	}
	if err := h.svc.Unassign(c.Context(), id); err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"message": "Đã bỏ áp phí sàn cho đối tác."})
}

// GET /admin/platform-fee/invoices?subscription_id=&status=&page=&page_size=
func (h *PlatformFeeHandler) AdminListInvoices(c *fiber.Ctx) error {
	var subID *uuid.UUID
	if raw := c.Query("subscription_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalidIDResponse(c, "Mã đăng ký không hợp lệ.")
		}
		subID = &id
	}
	out, err := h.svc.ListInvoicesAdmin(c.Context(), subID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// POST /admin/platform-fee/invoices/:id/verify — admin đối chiếu ngân hàng hộ đối tác.
func (h *PlatformFeeHandler) AdminVerifyInvoice(c *fiber.Ctx) error {
	id, ok, err := platformFeePathID(c, "id", "Mã hoá đơn")
	if !ok {
		return err
	}
	out, err := h.svc.VerifyInvoiceAdmin(c.Context(), id)
	if err != nil {
		return h.fail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// respondPartnerLocked: học viên thao tác trên khoá/lớp của đối tác hết hạn phí sàn -> 403 PARTNER_FEE_EXPIRED.
// Dùng ở các handler học tập có nhánh lỗi riêng (không đi qua RespondServiceError).
func respondPartnerLocked(c *fiber.Ctx, err error) (bool, error) {
	for _, known := range []*apperr.KnownError{service.ErrPartnerLocked, service.ErrPartnerFeeExpiredManage} {
		if errors.Is(err, known) {
			return true, c.Status(fiber.StatusForbidden).JSON(fiber.Map{"code": known.Code, "message": known.Message})
		}
	}
	return false, nil
}
