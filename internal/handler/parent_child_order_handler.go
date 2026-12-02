package handler

import (
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// CreateChildOrder POST /parent/children/:id/orders — phụ huynh mua ngay cho con (Idempotency-Key bắt buộc, kiểm ở
// router). Trả 201 với đơn của con; thanh toán tiếp bằng .../orders/:orderId/payment-intent như đơn con tự tạo.
func (h *ParentTuitionHandler) CreateChildOrder(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	var req dto.ParentChildOrderRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Hãy chọn từ 1 đến 10 khoá học hợp lệ.", "errors": errs})
	}
	key := strings.TrimSpace(c.Get(middleware.IdempotencyKeyHeader))
	order, svcErr := h.svc.CreateChildOrder(c.Context(), parentID, childID, key, req)
	if svcErr != nil {
		return respondChildOrderError(c, svcErr)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": order})
}

// CancelChildOrder POST /parent/children/:id/orders/:orderId/cancel — phụ huynh huỷ đơn chính mình đã mua cho con.
// Body tuỳ chọn { "reason": "..." }.
func (h *ParentTuitionHandler) CancelChildOrder(c *fiber.Ctx) error {
	parentID, childID, orderID, ok, err := parentOrderIDs(c)
	if !ok {
		return err
	}
	var req struct {
		Reason string `json:"reason"`
	}
	_ = c.BodyParser(&req)
	if svcErr := h.svc.CancelChildOrder(c.Context(), parentID, childID, orderID, strings.TrimSpace(req.Reason)); svcErr != nil {
		if errors.Is(svcErr, service.ErrInvalidStateTransition) {
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": "ERR_ORDER_NOT_CANCELLABLE", "message": "Đơn này không còn huỷ được."})
		}
		return respondParentPaymentError(c, svcErr)
	}
	return parentSuccess(c, fiber.Map{"order_id": orderID, "status": "cancelled"})
}

// respondChildOrderError: cùng mã lỗi như POST /orders cho các lỗi chung (voucher, đơn đang đối chiếu, khoá ngừng bán,
// lớp đầy...). Lỗi nghiệp vụ đã biết khác đi qua KnownError (liên kết, quyền, đã học, đơn mở, trùng lịch, chưa chọn lớp).
func respondChildOrderError(c *fiber.Ctx, err error) error {
	if body, ok := paymentStateConflict(err); ok {
		return c.Status(fiber.StatusConflict).JSON(body)
	}
	if writeVoucherFirstOrderOnly(c, err) {
		return nil
	}
	switch {
	case errors.Is(err, service.ErrCourseNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": "ERR_NOT_FOUND", "message": "Không tìm thấy khoá học."})
	case errors.Is(err, service.ErrVoucherPerUserLimitExceeded), errors.Is(err, service.ErrVoucherUsageLimitExceeded):
		// Lượt dùng mã xét trên CON (người học), không phải phụ huynh.
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VOUCHER_USAGE_LIMIT", "message": "Mã giảm giá đã hết lượt dùng của con."})
	case errors.Is(err, service.ErrCouponInvalid):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_COUPON_INVALID", "message": "Mã giảm giá không hợp lệ hoặc con không dùng được mã này."})
	case errors.Is(err, service.ErrVoucherNotApplicableToFreeOrder):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VOUCHER_NOT_APPLICABLE", "message": err.Error()})
	case errors.Is(err, service.ErrIdempotencyPayloadMismatch):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": "ERR_IDEMPOTENCY_MISMATCH", "message": "Yêu cầu trùng mã với lần trước nhưng nội dung khác."})
	case errors.Is(err, service.ErrOrderInProgress):
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"code": "ERR_ORDER_IN_PROGRESS", "message": err.Error()})
	}
	return RespondServiceError(c, err, internalErrorMessage)
}
