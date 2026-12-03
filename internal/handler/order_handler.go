package handler

import (
	"errors"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type OrderHandler struct {
	orderService   service.OrderServiceInterface
	paymentService service.PaymentServiceInterface
	permChecker    *middleware.PermissionChecker
}

func NewOrderHandler(orderService service.OrderServiceInterface, paymentService service.PaymentServiceInterface, permChecker *middleware.PermissionChecker) *OrderHandler {
	return &OrderHandler{
		orderService:   orderService,
		paymentService: paymentService,
		permChecker:    permChecker,
	}
}

// paymentStateConflict (review #76 vòng 3): lỗi nghiệp vụ 409 dùng chung cho payment-intent và huỷ
// đơn. ok=false khi err không thuộc nhóm này.
func paymentStateConflict(err error) (fiber.Map, bool) {
	switch {
	case errors.Is(err, service.ErrOrderExpired):
		return fiber.Map{"code": "ERR_ORDER_EXPIRED", "message": err.Error()}, true
	case errors.Is(err, service.ErrPaymentAlreadyDone):
		return fiber.Map{"code": "ERR_ORDER_ALREADY_PAID", "message": "Đơn hàng đã được thanh toán, khoá học đã được thêm vào tài khoản của bạn."}, true
	case errors.Is(err, service.ErrPaymentVerificationPending):
		body := fiber.Map{"code": "ERR_PAYMENT_VERIFYING", "message": err.Error()}
		// QA5 S5-03 (contract C2): hold do đơn đã huỷ có mốc hết chặn; web hiện "Có thể mua lại sau HH:mm".
		var withRetry interface{ RetryAfter() (time.Time, bool) }
		if errors.As(err, &withRetry) {
			if at, ok := withRetry.RetryAfter(); ok {
				body["retry_after_at"] = at.Format(time.RFC3339)
			}
		}
		return body, true
	// Review QA2 H2: khoa ngung ban (archived) -> 409 COURSE_NOT_FOR_SALE (cart/buy_now va mo phien thanh toan cua don cu).
	case errors.Is(err, service.ErrCourseNotForSale):
		return fiber.Map{"code": "COURSE_NOT_FOR_SALE", "message": service.ErrCourseNotForSale.Message}, true
	}
	return nil, false
}

// orderErrorStatus ánh xạ lỗi phân quyền (H-06, audit 260909 vòng 2) sang HTTP 404; trả 0 khi
// không nhận diện được để caller giữ nguyên xử lý hiện có. Đơn của người khác là đơn "không xem được"
// nên trả 404 y như id không tồn tại: 403 sẽ xác nhận cho người lạ rằng đơn đó có thật (A-23, QA hồi quy 03/10).
//
// W2-A: id không tồn tại (ErrOrderNotFound) cũng thuộc nhóm này. Trước đây Cancel/CreatePaymentIntent/CheckPayment
// chỉ ánh xạ ErrOrderForbidden, còn id không tồn tại rơi xuống 400 kèm câu "order not found" riêng, nên người lạ
// phân biệt được "đơn của người khác" (404) với "id không có" (400). Nay cả hai cùng 404 cùng thông điệp.
func orderErrorStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrOrderForbidden), errors.Is(err, service.ErrOrderNotFound):
		return fiber.StatusNotFound
	default:
		return 0
	}
}

// getAuthUserID lấy user_id đã được AuthMiddleware set vào Locals dưới dạng uuid.UUID.
//
// H-06 (audit 260909 vòng 2) — bug tiềm ẩn tìm thấy khi sửa IDOR: TOÀN BỘ handler trong file
// này trước đây đọc Locals("user_id") rồi ép kiểu ".(string)" (userIDStr.(string)), trong khi
// AuthMiddleware.set thẳng uuid.UUID (c.Locals("user_id", claims.UserID) — xem
// auth_middleware.go). Type assertion 1 giá trị sai kiểu sẽ PANIC (không phải trả lỗi) —
// nghĩa là MỌI request đã đăng nhập tới /api/orders/* đều panic (bị recover middleware
// bắt lại thành 500) trước khi chạy tới bất kỳ logic nào, kể cả check quyền sở hữu H-06 đang
// sửa. Không thể verify IDOR fix nếu handler không chạy được tới đó nên phải sửa cùng lúc.
func getAuthUserID(c *fiber.Ctx) (uuid.UUID, bool) {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	return userID, ok
}

func (h *OrderHandler) CreateOrder(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	var req dto.CreateOrderRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_REQUEST",
			"message": "Invalid request body",
		})
	}

	// M-01 (audit 260909 vòng 2): trước đây handler này không gọi ValidateStruct lần nào —
	// tag validate trên DTO (nếu có) hoàn toàn vô tác dụng.
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_VALIDATION",
			"message": "Validation failed",
			"errors":  errs,
		})
	}

	order, err := h.orderService.CreateOrder(c.Context(), userID, req)
	if err != nil {
		// B4 (QA vòng 2 N17): đã có đơn còn hạn cho khoá này — 409 để web dẫn user sang
		// "Đơn hàng của tôi" thay vì báo lỗi chung chung.
		if errors.Is(err, service.ErrOrderInProgress) {
			// Đơn đang mở do phụ huynh đặt: cùng mã, thêm created_by_parent để web nói rõ chỉ phụ huynh huỷ được.
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"code":              "ERR_ORDER_IN_PROGRESS",
				"message":           err.Error(),
				"created_by_parent": errors.Is(err, service.ErrParentOrderPending),
			})
		}
		// Chọn lớp: lớp đã đầy / không còn mở -> 409 CLASS_FULL / 400 CLASS_NOT_OPEN kèm course_id, class_id để web chỉ đúng mục;
		// khoá học theo lớp chưa có lớp mở còn chỗ -> 409 COURSE_NO_OPEN_CLASS kèm course_id (cùng mã với giỏ hàng, ghi danh miễn phí);
		// đã học khoá này -> 409 ERR_ALREADY_ENROLLED kèm course_id (trước đây rơi vào 400 ERR_CREATE_ORDER chung).
		var known *apperr.KnownError
		if errors.As(err, &known) && (known.Code == service.ClassFullCode || known.Code == service.ClassNotOpenCode ||
			known.Code == service.CourseNoOpenClassCode || known.Code == service.ChildAlreadyEnrolledCode) {
			return c.Status(known.Status).JSON(knownErrorBody(known))
		}
		// QA2 F-02: voucher "đơn hàng đầu tiên" mà user đã có đơn — cùng mã lỗi với GET /vouchers/code/:code.
		if writeVoucherFirstOrderOnly(c, err) {
			return nil
		}
		// Review #76 vòng 4: đơn trước cùng khoá đã cấp mã và đang đối chiếu (kể cả vừa huỷ) →
		// 409 ERR_PAYMENT_VERIFYING kèm câu riêng của ErrPreviousOrderVerifying.
		if body, ok := paymentStateConflict(err); ok {
			return c.Status(fiber.StatusConflict).JSON(body)
		}
		// Mã giảm giá bị từ chối: mã theo nguyên nhân (ERR_VOUCHER_EXPIRED, ERR_VOUCHER_USAGE_LIMIT...), câu giữ "invalid coupon".
		var coupon *service.CouponRejection
		if errors.As(err, &coupon) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": coupon.Code, "message": coupon.Error()})
		}
		if errors.Is(err, service.ErrVoucherNotApplicableToFreeOrder) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VOUCHER_NOT_APPLICABLE", "message": err.Error()})
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_CREATE_ORDER",
			"message": err.Error(),
		})
	}

	return c.Status(fiber.StatusCreated).JSON(order)
}

// GetOrder - GET /api/v1/orders/:id
func (h *OrderHandler) GetOrder(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	orderID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_ID",
			"message": "Invalid order ID",
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, userID)
	order, err := h.orderService.GetOrderByID(c.Context(), orderID, userID, isAdmin)
	if err != nil {
		if status := orderErrorStatus(err); status != 0 {
			return c.Status(status).JSON(fiber.Map{
				"code":    "ERR_NOT_FOUND",
				"message": "Order not found",
			})
		}
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"code":    "ERR_NOT_FOUND",
			"message": "Order not found",
		})
	}

	return c.JSON(order)
}

// GetUserOrders - GET /api/v1/orders/me
func (h *OrderHandler) GetUserOrders(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "10"))
	status := c.Query("status", "")

	orders, err := h.orderService.GetUserOrders(c.Context(), userID, page, limit, status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"code":    "ERR_GET_ORDERS",
			"message": err.Error(),
		})
	}

	return c.JSON(orders)
}

// CancelOrder - POST /api/v1/orders/:id/cancel
func (h *OrderHandler) CancelOrder(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	orderID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_ID",
			"message": "Invalid order ID",
		})
	}

	var req dto.CancelOrderRequest
	c.BodyParser(&req)

	isAdmin := isAdminActor(c, h.permChecker, userID)
	err = h.orderService.CancelOrder(c.Context(), userID, orderID, isAdmin, req.Reason)
	if err != nil {
		// Q8: ngân hàng không trả lời mà chủ đơn đã báo chuyển khoản → 503 để web phân biệt với "đang đối chiếu" (409).
		if errors.Is(err, service.ErrPaymentProviderUnavailable) {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"code": "ERR_PAYMENT_PROVIDER_UNAVAILABLE", "message": err.Error()})
		}
		// Review #76 vòng 3 MAJOR 3: đơn có mã đã được thanh toán / đang đối chiếu → 409 kèm câu tiếng Việt.
		if body, ok := paymentStateConflict(err); ok {
			return c.Status(fiber.StatusConflict).JSON(body)
		}
		if status := orderErrorStatus(err); status != 0 {
			return c.Status(status).JSON(fiber.Map{
				"code":    "ERR_NOT_FOUND",
				"message": "Order not found",
			})
		}
		// Đơn phụ huynh tạo cho con: 403 ERR_ORDER_CREATED_BY_PARENT (con không huỷ, phụ huynh huỷ ở route phụ huynh).
		if errors.Is(err, service.ErrParentCreatedOrder) {
			return RespondServiceError(c, err, internalErrorMessage)
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_CANCEL_ORDER",
			"message": err.Error(),
		})
	}

	return c.JSON(fiber.Map{
		"message": "Order cancelled successfully",
	})
}

// CreatePaymentIntent - POST /api/v1/orders/:id/payment-intent
func (h *OrderHandler) CreatePaymentIntent(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	orderID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_ID",
			"message": "Invalid order ID",
		})
	}

	var req dto.CreatePaymentIntentRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_REQUEST",
			"message": "Invalid request body",
		})
	}

	// M-01 (audit 260909 vòng 2): xem ghi chú ở CreateOrder.
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_VALIDATION",
			"message": "Validation failed",
			"errors":  errs,
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, userID)
	paymentIntent, err := h.paymentService.CreatePaymentIntent(c.Context(), userID, orderID, isAdmin, req.PaymentMethod)
	if err != nil {
		// Review #76 MAJOR 2 / vòng 3: đơn quá hạn giữ, đã thanh toán, hoặc đang đối chiếu → 409 lỗi
		// nghiệp vụ có code riêng để web báo đúng tình huống thay vì lỗi chung.
		if body, ok := paymentStateConflict(err); ok {
			return c.Status(fiber.StatusConflict).JSON(body)
		}
		// QA2 F-02 (review M1): voucher "đơn hàng đầu tiên" bị kiểm lại lúc xin mã thanh toán -> 409 có mã riêng.
		if writeVoucherFirstOrderOnly(c, err) {
			return nil
		}
		if status := orderErrorStatus(err); status != 0 {
			return c.Status(status).JSON(fiber.Map{
				"code":    "ERR_NOT_FOUND",
				"message": "Order not found",
			})
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_CREATE_PAYMENT",
			"message": err.Error(),
		})
	}

	return c.JSON(paymentIntent)
}

// GetPaymentStatus - GET /api/v1/orders/:id/payment-status
// This will call gRPC to check transaction status
func (h *OrderHandler) GetPaymentStatus(c *fiber.Ctx) error {
	// H-06 (audit 260909 vòng 2): trước đây route này KHÔNG đọc user_id gì cả — bất kỳ user
	// đăng nhập nào biết orderID cũng xem được trạng thái thanh toán đơn hàng của người khác.
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	orderID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_ID",
			"message": "Invalid order ID",
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, userID)
	status, err := h.paymentService.GetPaymentStatus(c.Context(), orderID, userID, isAdmin)
	if err != nil {
		if respStatus := orderErrorStatus(err); respStatus != 0 {
			return c.Status(respStatus).JSON(fiber.Map{
				"code":    "ERR_NOT_FOUND",
				"message": "Order not found",
			})
		}
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{
			"code":    "ERR_NOT_FOUND",
			"message": err.Error(),
		})
	}

	return c.JSON(status)
}

// CheckPayment - POST /api/v1/orders/:id/check-payment
// Explicitly trigger a check with the transaction service via gRPC
func (h *OrderHandler) CheckPayment(c *fiber.Ctx) error {
	// H-06: cùng lý do GetPaymentStatus — route trước đây không đọc user_id, ai cũng trigger
	// check + xem kết quả thanh toán đơn hàng của người khác được.
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
	}

	orderID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_ID",
			"message": "Invalid order ID",
		})
	}

	isAdmin := isAdminActor(c, h.permChecker, userID)
	// POST check-payment là nút "Tôi đã chuyển khoản": ghi nhận chủ đơn đã báo chuyển khoản rồi kiểm tra.
	status, err := h.paymentService.ConfirmTransferAndCheck(c.Context(), orderID, userID, isAdmin)
	if err != nil {
		if respStatus := orderErrorStatus(err); respStatus != 0 {
			return c.Status(respStatus).JSON(fiber.Map{
				"code":    "ERR_NOT_FOUND",
				"message": "Order not found",
			})
		}
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_CHECK_PAYMENT",
			"message": err.Error(),
		})
	}

	return c.JSON(status)
}
