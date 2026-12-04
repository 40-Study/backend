package handler

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// OrgOwnershipTransferService: phần của service.OrgOwnershipTransferService mà handler cần.
type OrgOwnershipTransferService interface {
	Request(ctx context.Context, orgID, initiatorID, targetID uuid.UUID, keepAs, password, initiatorOTP string) (*dto.OrgOwnershipTransferDTO, error)
	Get(ctx context.Context, orgID, callerID uuid.UUID) (*dto.OrgOwnershipTransferDTO, error)
	Cancel(ctx context.Context, orgID, callerID uuid.UUID) (out *dto.OrgOwnershipTransferDTO, declined bool, err error)
	Accept(ctx context.Context, orgID, callerID uuid.UUID, otp string) (*dto.OrgOwnershipTransferDTO, error)
}

// OrgOwnershipTransferHandler: chuyển quyền sở hữu tổ chức (GD0 B0d). Phân quyền nằm ở service (chủ tổ chức theo TÊN vai,
// người nhận theo yêu cầu đang chờ), không qua RequireOrgPermission: ORG_ADMIN có đủ quyền tổ chức nhưng không được chuyển.
type OrgOwnershipTransferHandler struct {
	svc OrgOwnershipTransferService
}

func NewOrgOwnershipTransferHandler(svc OrgOwnershipTransferService) *OrgOwnershipTransferHandler {
	return &OrgOwnershipTransferHandler{svc: svc}
}

// transferContext: người gọi + tổ chức trên URL; ghi phản hồi lỗi và trả ok=false khi thiếu/sai.
func transferContext(c *fiber.Ctx) (userID, orgID uuid.UUID, ok bool, err error) {
	userID, has := getUserIDFromCtx(c)
	if !has || userID == uuid.Nil {
		return uuid.Nil, uuid.Nil, false, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"message": "Unauthorized"})
	}
	orgID, perr := uuid.Parse(c.Params("id"))
	if perr != nil || orgID == uuid.Nil {
		return uuid.Nil, uuid.Nil, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "organization_id không hợp lệ", "code": "INVALID_ORGANIZATION_ID",
		})
	}
	return userID, orgID, true, nil
}

func transferServiceError(c *fiber.Ctx, err error) error {
	if handled, sendErr := respondIfKnownError(c, err); handled {
		return sendErr
	}
	log.Printf("[ERROR] ownership transfer %s %s: %v", c.Method(), c.Path(), err)
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "Không xử lý được yêu cầu chuyển quyền sở hữu, vui lòng thử lại."})
}

func transferValidationFailed(c *fiber.Ctx, errs []utils.ValidationError) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Dữ liệu không hợp lệ", "code": "ERR_VALIDATION", "errors": errs})
}

// auditTransfer gắn tổ chức + người nhận/giữ vai cho dòng nhật ký (sau khi service đã xác nhận người gọi trong tổ chức).
func auditTransfer(c *fiber.Ctx, orgID uuid.UUID, t *dto.OrgOwnershipTransferDTO) {
	middleware.SetAuditOrganization(c, orgID)
	if t == nil {
		return
	}
	middleware.SetAuditMeta(c, map[string]any{
		"from_user_id": t.From.ID, "target_user_id": t.To.ID, "target_user_name": t.To.UserName, "keep_as": t.KeepAs,
	})
}

// Request: POST /organizations/:id/ownership-transfer {target_user_id, keep_as, password?, initiator_otp?}.
func (h *OrgOwnershipTransferHandler) Request(c *fiber.Ctx) error {
	userID, orgID, ok, err := transferContext(c)
	if !ok {
		return err
	}
	var req dto.OrgOwnershipTransferRequestDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Dữ liệu gửi lên không hợp lệ", "code": "ERR_VALIDATION"})
	}
	req.TargetUserID = strings.TrimSpace(req.TargetUserID)
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return transferValidationFailed(c, errs)
	}
	targetID, _ := uuid.Parse(req.TargetUserID)
	out, err := h.svc.Request(c.UserContext(), orgID, userID, targetID, req.KeepAs, req.Password, req.InitiatorOTP)
	if errors.Is(err, service.ErrOwnershipTransferInitiatorOTPSent) {
		// Người chuyển chưa có mật khẩu: đã gửi mã tới email của họ (202, chưa tạo yêu cầu). Ghi nhật ký kèm kết quả.
		middleware.SetAuditOrganization(c, orgID)
		middleware.SetAuditMeta(c, map[string]any{"result": "initiator_otp_sent", "target_user_id": targetID, "keep_as": req.KeepAs})
		return transferServiceError(c, err)
	}
	if err != nil {
		return transferServiceError(c, err)
	}
	auditTransfer(c, orgID, out)
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Đã gửi mã xác nhận tới email của người nhận.",
		"data":    out,
	})
}

// Get: GET /organizations/:id/ownership-transfer (chủ tổ chức hoặc người nhận).
func (h *OrgOwnershipTransferHandler) Get(c *fiber.Ctx) error {
	userID, orgID, ok, err := transferContext(c)
	if !ok {
		return err
	}
	out, err := h.svc.Get(c.UserContext(), orgID, userID)
	if err != nil {
		return transferServiceError(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// Cancel: DELETE /organizations/:id/ownership-transfer (chủ tổ chức huỷ, hoặc người nhận từ chối).
func (h *OrgOwnershipTransferHandler) Cancel(c *fiber.Ctx) error {
	userID, orgID, ok, err := transferContext(c)
	if !ok {
		return err
	}
	out, declined, err := h.svc.Cancel(c.UserContext(), orgID, userID)
	if err != nil {
		return transferServiceError(c, err)
	}
	auditTransfer(c, orgID, out)
	if declined {
		middleware.SetAuditAction(c, model.AuditActionOrganizationOwnershipTransferDecline)
		return c.JSON(fiber.Map{"message": "Đã từ chối nhận quyền sở hữu tổ chức.", "declined": true})
	}
	return c.JSON(fiber.Map{"message": "Đã huỷ yêu cầu chuyển quyền sở hữu.", "declined": false})
}

// Accept: POST /organizations/:id/ownership-transfer/accept {otp} (người nhận).
func (h *OrgOwnershipTransferHandler) Accept(c *fiber.Ctx) error {
	userID, orgID, ok, err := transferContext(c)
	if !ok {
		return err
	}
	var req dto.OrgOwnershipTransferAcceptDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Dữ liệu gửi lên không hợp lệ", "code": "ERR_VALIDATION"})
	}
	req.OTP = strings.TrimSpace(req.OTP)
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return transferValidationFailed(c, errs)
	}
	out, err := h.svc.Accept(c.UserContext(), orgID, userID, req.OTP)
	if err != nil {
		// Review L6: lần nhập mã sai / hết lượt cũng ghi nhật ký tổ chức (người gọi chắc chắn là người nhận của yêu cầu
		// trong tổ chức này: người khác nhận 404 trước bước so mã). Không ghi mã.
		if result := failedAcceptResult(err); result != "" {
			middleware.SetAuditRecordOnFailure(c)
			middleware.SetAuditOrganization(c, orgID)
			middleware.SetAuditMeta(c, map[string]any{"result": result, "target_user_id": userID.String()})
		}
		return transferServiceError(c, err)
	}
	auditTransfer(c, orgID, out)
	return c.JSON(fiber.Map{
		"message": "Bạn đã trở thành chủ tổ chức. Phiên đăng nhập sẽ được làm mới để cập nhật quyền.",
		"data":    out,
	})
}

// failedAcceptResult: kết quả ghi vào nhật ký cho lần nhận thất bại do mã ("" = không ghi).
func failedAcceptResult(err error) string {
	switch {
	case errors.Is(err, service.ErrDeleteOTPInvalid):
		return "invalid_otp"
	case errors.Is(err, service.ErrDeleteOTPTooManyTries):
		return "too_many_attempts"
	}
	return ""
}
