package handler

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// ParentTuitionHandler — /parent/children/:id/orders/* (Discord #8, phụ huynh trả hộ đơn của con).
type ParentTuitionHandler struct {
	svc service.ParentTuitionServiceInterface
}

func NewParentTuitionHandler(svc service.ParentTuitionServiceInterface) *ParentTuitionHandler {
	return &ParentTuitionHandler{svc: svc}
}

// parentChildIDs đọc id phụ huynh (token) và id con trên URL. ok=false: đã trả lỗi.
func parentChildIDs(c *fiber.Ctx) (parentID, childID uuid.UUID, ok bool, err error) {
	parentID, isUser := c.Locals("user_id").(uuid.UUID)
	if !isUser || parentID == uuid.Nil {
		return uuid.Nil, uuid.Nil, false, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}
	childID, perr := uuid.Parse(c.Params("id"))
	if perr != nil {
		return uuid.Nil, uuid.Nil, false, invalidIDResponse(c, "ID học sinh không hợp lệ.")
	}
	return parentID, childID, true, nil
}

// parentOrderIDs = parentChildIDs + :orderId.
func parentOrderIDs(c *fiber.Ctx) (parentID, childID, orderID uuid.UUID, ok bool, err error) {
	parentID, childID, ok, err = parentChildIDs(c)
	if !ok {
		return
	}
	orderID, perr := uuid.Parse(c.Params("orderId"))
	if perr != nil {
		return uuid.Nil, uuid.Nil, uuid.Nil, false, invalidIDResponse(c, "ID đơn hàng không hợp lệ.")
	}
	return parentID, childID, orderID, true, nil
}

func parentSuccess(c *fiber.Ctx, data interface{}) error {
	return c.JSON(fiber.Map{"message": "success", "data": data})
}

// respondParentPaymentError: lỗi nghiệp vụ thanh toán dùng đúng mã như /orders (paymentStateConflict, voucher đơn đầu,
// ngân hàng gián đoạn), lỗi phân quyền/404 là KnownError; còn lại 500 chung, không lộ câu lỗi nội bộ.
func respondParentPaymentError(c *fiber.Ctx, err error) error {
	if body, ok := paymentStateConflict(err); ok {
		return c.Status(fiber.StatusConflict).JSON(body)
	}
	if writeVoucherFirstOrderOnly(c, err) {
		return nil
	}
	switch {
	case errors.Is(err, service.ErrPaymentProviderUnavailable):
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"code": "ERR_PAYMENT_PROVIDER_UNAVAILABLE", "message": err.Error()})
	case errors.Is(err, service.ErrInvalidStateTransition):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": "ERR_ORDER_NOT_PAYABLE", "message": "Đơn hàng này không còn thanh toán được (đã huỷ hoặc không ở trạng thái chờ thanh toán)."})
	}
	return RespondServiceError(c, err, internalErrorMessage)
}

// ListChildOrders GET /parent/children/:id/orders?status=&page=&limit=
func (h *ParentTuitionHandler) ListChildOrders(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	list, svcErr := h.svc.ListChildOrders(c.Context(), parentID, childID, c.QueryInt("page", 1), c.QueryInt("limit", 10), c.Query("status"))
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, list)
}

// GetChildOrder GET /parent/children/:id/orders/:orderId
func (h *ParentTuitionHandler) GetChildOrder(c *fiber.Ctx) error {
	parentID, childID, orderID, ok, err := parentOrderIDs(c)
	if !ok {
		return err
	}
	order, svcErr := h.svc.GetChildOrder(c.Context(), parentID, childID, orderID)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, order)
}

// CreatePaymentIntent POST /parent/children/:id/orders/:orderId/payment-intent (Idempotency-Key bắt buộc, kiểm ở router).
func (h *ParentTuitionHandler) CreatePaymentIntent(c *fiber.Ctx) error {
	parentID, childID, orderID, ok, err := parentOrderIDs(c)
	if !ok {
		return err
	}
	var req dto.CreatePaymentIntentRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Phương thức thanh toán phải là qr_transfer hoặc bank_transfer.", "errors": errs})
	}
	intent, svcErr := h.svc.CreatePaymentIntent(c.Context(), parentID, childID, orderID, req.PaymentMethod)
	if svcErr != nil {
		return respondParentPaymentError(c, svcErr)
	}
	return parentSuccess(c, intent)
}

// GetPaymentStatus GET /parent/children/:id/orders/:orderId/payment-status
func (h *ParentTuitionHandler) GetPaymentStatus(c *fiber.Ctx) error {
	parentID, childID, orderID, ok, err := parentOrderIDs(c)
	if !ok {
		return err
	}
	st, svcErr := h.svc.GetPaymentStatus(c.Context(), parentID, childID, orderID)
	if svcErr != nil {
		return respondParentPaymentError(c, svcErr)
	}
	return parentSuccess(c, st)
}

// CheckPayment POST /parent/children/:id/orders/:orderId/check-payment ("Tôi đã chuyển khoản").
func (h *ParentTuitionHandler) CheckPayment(c *fiber.Ctx) error {
	parentID, childID, orderID, ok, err := parentOrderIDs(c)
	if !ok {
		return err
	}
	st, svcErr := h.svc.ConfirmTransfer(c.Context(), parentID, childID, orderID)
	if svcErr != nil {
		return respondParentPaymentError(c, svcErr)
	}
	return parentSuccess(c, st)
}

// DownloadReceipt GET /parent/children/:id/orders/:orderId/receipt — file PDF.
func (h *ParentTuitionHandler) DownloadReceipt(c *fiber.Ctx) error {
	parentID, childID, orderID, ok, err := parentOrderIDs(c)
	if !ok {
		return err
	}
	file, svcErr := h.svc.Receipt(c.Context(), parentID, childID, orderID)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	c.Set(fiber.HeaderContentType, "application/pdf")
	c.Set(fiber.HeaderContentDisposition, `attachment; filename="`+file.Filename+`"`)
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	return c.Send(file.Content)
}
