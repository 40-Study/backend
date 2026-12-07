package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// ErrOrderForbidden (H-06, audit 260909 vòng 2): GetOrder/Cancel/PaymentIntent/PaymentStatus/
// CheckPayment trước đây không kiểm tra order.UserID với actor gọi API — bất kỳ user đăng
// nhập nào biết orderID (UUID có thể đoán được qua thứ tự tạo hoặc rò rỉ) đều xem/hủy/thao
// tác thanh toán đơn hàng của người khác. Dùng chung 1 error cho mọi service (order/payment)
// vì cùng 1 khái niệm "không phải chủ đơn hàng, không phải admin".
var ErrOrderForbidden = errors.New("forbidden: not the order owner")

var (
	ErrOrderNotFound          = errors.New("order not found")
	ErrInvalidStateTransition = errors.New("invalid state transition")
	ErrOrderAlreadyCompleted  = errors.New("order already completed")
	ErrOrderAlreadyCancelled  = errors.New("order already cancelled")
	ErrDuplicateOrderItem     = errors.New("duplicate order item")
	ErrAmountMismatch         = errors.New("amount mismatch")
	ErrAlreadyEnrolled        = errors.New("already enrolled in course")
	ErrCouponInvalid          = errors.New("invalid coupon")
	// ErrVoucherNotApplicableToFreeOrder (M-06, review vòng 5) — thông báo RÕ RÀNG hơn cho
	// đúng 1 trường hợp: user nhập voucher hợp lệ (mã đúng/còn hạn/còn lượt) nhưng đơn là 0đ
	// (khóa miễn phí hoặc giỏ chỉ toàn khóa 0đ) nên calculateVoucherDiscountDecimal luôn ra
	// discount<=0 trên subtotal=0 -> ValidateAndApplyVoucher trả ErrVoucherNotApplicable. TRƯỚC
	// ĐÂY bị làm phẳng thành ErrCouponInvalid ("invalid coupon") giống mọi lỗi voucher khác —
	// user không hiểu TẠI SAO mã hợp lệ lại bị từ chối. Hành vi TỪ CHỐI voucher trên đơn 0đ vẫn
	// GIỮ NGUYÊN (khớp web voucher.service.ts) — đây là BREAKING CHANGE CÓ CHỦ ĐÍCH so với hành
	// vi CŨ HƠN NỮA (trước H3-03 vòng 4, backend từng vẫn tạo đơn 0đ có voucher, chỉ là discount
	// không có tác dụng gì) — ghi rõ trong báo cáo vòng 5 để team-lead xác nhận web đã sẵn sàng.
	ErrVoucherNotApplicableToFreeOrder = errors.New("Voucher không áp dụng cho đơn 0đ")
	ErrCourseNotFound                  = errors.New("course not found")
	ErrIdempotencyPayloadMismatch      = errors.New("idempotency payload mismatch")
	ErrIdempotencyKeyNotFound          = errors.New("idempotency key not found")
	ErrIdempotencyKeyExpired           = errors.New("idempotency key expired")
	// ErrOrderInProgress (B4, QA vòng 2 N17): user đã có đơn còn hạn (pending/processing) chứa
	// khoá học đang mua mà không trả lại được đơn cũ (đơn đã mở phiên thanh toán, khác tập khoá,
	// hoặc có mã giảm giá). Handler trả 409; message tiếng Việt vì web hiển thị thẳng.
	ErrOrderInProgress = errors.New("Bạn đang có đơn hàng chưa thanh toán cho khoá học này. Hãy tiếp tục thanh toán hoặc huỷ đơn đó trong mục Đơn hàng của tôi.")
	// ErrOrderExpired (review #76 MAJOR 2): đơn đã quá hạn giữ (orderHoldExpiresAt) nên không mở
	// phiên thanh toán mới được. Handler trả 409 code ERR_ORDER_EXPIRED; message tiếng Việt vì web
	// hiển thị thẳng và dẫn user tạo đơn mới.
	ErrOrderExpired = errors.New("Đơn hàng đã hết hạn giữ chỗ. Vui lòng tạo đơn mới để thanh toán theo giá hiện tại.")
)

// ErrPreviousOrderVerifying (review #76 vòng 4): CreateOrder bị chặn vì một đơn trước cho khoá này
// đã cấp mã chuyển khoản và đang được đối chiếu (xem paymentVerificationHold). errors.Is với
// ErrPaymentVerificationPending → handler trả 409 ERR_PAYMENT_VERIFYING; câu riêng cho việc mua lại.
var ErrPreviousOrderVerifying error = previousOrderVerifyingError{}

// previousOrderVerifyingError: RetryAfterAt != nil khi chặn chỉ do đơn ĐÃ HUỶ (hết chặn đúng mốc đó,
// QA5 S5-03, contract C2); nil khi còn đơn processing đang đối chiếu (không có mốc, hết khi đối chiếu xong).
type previousOrderVerifyingError struct{ RetryAfterAt *time.Time }

func (previousOrderVerifyingError) Error() string {
	return "Đơn trước của bạn cho khoá học này đã được cấp mã chuyển khoản và đang được đối chiếu với ngân hàng. Nếu bạn đã chuyển khoản, đừng chuyển lại; xem kết quả tại Đơn hàng của tôi."
}

func (previousOrderVerifyingError) Unwrap() error { return ErrPaymentVerificationPending }

// Is: mọi previousOrderVerifyingError (có hay không có mốc) đều khớp sentinel ErrPreviousOrderVerifying.
func (previousOrderVerifyingError) Is(target error) bool {
	_, ok := target.(previousOrderVerifyingError)
	return ok
}

// RetryAfter trả mốc được mua lại (RFC3339 ở handler); ok=false khi không có mốc cụ thể.
func (e previousOrderVerifyingError) RetryAfter() (time.Time, bool) {
	if e.RetryAfterAt == nil {
		return time.Time{}, false
	}
	return *e.RetryAfterAt, true
}

type OrderServiceInterface interface {
	CreateOrder(ctx context.Context, userID uuid.UUID, req dto.CreateOrderRequest) (*dto.OrderResponse, error)
	GetOrderByID(ctx context.Context, orderID, actorUserID uuid.UUID, isAdmin bool) (*dto.OrderResponse, error)
	GetOrderByNumber(ctx context.Context, orderNumber string) (*dto.OrderResponse, error)
	GetUserOrders(ctx context.Context, userID uuid.UUID, page, limit int, status string) (*dto.OrderListResponse, error)
	CancelOrder(ctx context.Context, userID, orderID uuid.UUID, isAdmin bool, reason string) error
}

type OrderService struct {
	orderRepo          repository.OrderRepositoryInterface
	orderItemRepo      repository.OrderItemRepositoryInterface
	courseRepo         repository.CourseRepositoryInterface
	cartRepo           repository.CartItemRepositoryInterface
	idempotencyKeyRepo repository.IdempotencyKeyRepositoryInterface
	// voucherService (item 24, review web vòng 1): CreateOrder validate/áp mã giảm giá qua
	// bảng vouchers thay vì coupons.
	voucherService VoucherServiceInterface
	// paymentReconciler (review #76 vòng 3 MAJOR 3): đối chiếu ngân hàng trước khi huỷ đơn
	// processing có mã chuyển khoản. OrderService không có gRPC nên nhận từ PaymentService qua
	// SetPaymentReconciler (app/services.go). nil = fail-closed: không cho huỷ đơn có mã.
	paymentReconciler PaymentReconciler
	// classSelection: chọn lớp khi mua (class_selection_service.go). nil = tính năng tắt: class_id/class_selections bị bỏ qua.
	classSelection *ClassSelectionService
	// completionNotifier: báo đơn 0đ phụ huynh mua cho con (con + phụ huynh) sau commit, cùng kênh với đơn trả tiền.
	completionNotifier *PaymentCompletionNotifier
}

// SetClassSelection nối luồng chọn lớp (gọi 1 lần lúc khởi tạo, app/services.go).
func (s *OrderService) SetClassSelection(cs *ClassSelectionService) { s.classSelection = cs }

// SetCompletionNotifier nối kênh báo đơn hoàn tất (app/payment_completion_wiring.go).
func (s *OrderService) SetCompletionNotifier(n *PaymentCompletionNotifier) { s.completionNotifier = n }

// PaymentReconciler — phần của PaymentService mà OrderService cần khi huỷ đơn.
type PaymentReconciler interface {
	ReconcileBeforeCancel(ctx context.Context, orderID uuid.UUID) error
}

// SetPaymentReconciler nối bộ đối chiếu thanh toán (gọi 1 lần lúc khởi tạo, app/services.go).
func (s *OrderService) SetPaymentReconciler(r PaymentReconciler) {
	s.paymentReconciler = r
}

// hasPaymentCode — đơn đã mở phiên thanh toán (có mã chuyển khoản) nên có thể đã có tiền về.
func hasPaymentCode(order *model.Order) bool {
	return order.PaymentTransactionID != nil && *order.PaymentTransactionID != ""
}

// paymentCodeOf trả MÃ THANH TOÁN (nội dung chuyển khoản) của đơn để tra ngân hàng, "" nếu không còn biết.
// payment_code là nguồn chính. Đơn chưa hoàn tất mà chưa có payment_code (cấp mã trước khi có cột đó, chưa
// backfill) thì payment_transaction_id vẫn là mã thanh toán. Đơn completed/refunded KHÔNG được rơi về
// payment_transaction_id: lúc đó nó là mã giao dịch ngân hàng, tra bằng nó luôn ra not_found (và tốn một lần
// đăng nhập MB mỗi lần gọi), nên đơn cũ mất mã trả "" thay vì tra sai.
func paymentCodeOf(order *model.Order) string {
	if order.PaymentCode != nil && *order.PaymentCode != "" {
		return *order.PaymentCode
	}
	if order.Status == "completed" || order.Status == "refunded" {
		return ""
	}
	if order.PaymentTransactionID != nil {
		return *order.PaymentTransactionID
	}
	return ""
}

// M3-09 (review vòng 3b, bổ sung vòng 4): TRƯỚC ĐÂY NewOrderService còn nhận couponRepo/
// enrollmentRepo/orderHistoryRepo — cả 3 đã 0 lần được đọc trong order_service.go (grep xác
// nhận): couponRepo bỏ hẳn sau khi CompleteOrder (dùng flow coupon cũ) bị xóa ở vòng 3b;
// enrollmentRepo (bare, không tx-bound) cùng số phận — mọi thao tác enrollment giờ đi qua
// enrollmentRepoTx dựng từ txDB (H2-06/H2-03, vòng 3); orderHistoryRepo (bare) tương tự — mọi
// ghi history giờ đi qua orderHistoryRepoTx. Giữ lại field/tham số DEAD chỉ để "tương thích" là
// mầm mống nhầm lẫn cho người đọc sau (tưởng còn được dùng) — xóa hẳn khỏi cả struct lẫn
// constructor, cập nhật app/services.go cùng lượt.
func NewOrderService(
	orderRepo repository.OrderRepositoryInterface,
	orderItemRepo repository.OrderItemRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface,
	cartRepo repository.CartItemRepositoryInterface,
	idempotencyKeyRepo repository.IdempotencyKeyRepositoryInterface,
	voucherService VoucherServiceInterface,
) *OrderService {
	return &OrderService{
		orderRepo:          orderRepo,
		orderItemRepo:      orderItemRepo,
		courseRepo:         courseRepo,
		cartRepo:           cartRepo,
		idempotencyKeyRepo: idempotencyKeyRepo,
		voucherService:     voucherService,
	}
}

// Order status transitions
var validTransitions = map[string][]string{
	"pending":    {"processing", "cancelled"},
	"processing": {"completed", "failed", "cancelled"},
	"completed":  {"refunded"},
	"failed":     {"pending"}, // Allow retry
	"cancelled":  {},
	"refunded":   {},
	// "expired" (M3-04, review vòng 4): TRƯỚC ĐÂY không có key này — isValidTransition("expired",
	// ...) luôn false một cách NGẪU NHIÊN (không có key -> map trả zero-value {}), không phải
	// chủ đích. Sau khi B3-01 được vá, đơn thực sự chuyển "expired" (CheckAndProcessPayment hết
	// hạn mã thanh toán, hoặc lazy sweep của CreateOrder — cả hai đều đi qua
	// releaseOrderAndTransition, không qua isValidTransition/CancelOrder). Khai báo TƯỜNG MINH
	// là trạng thái CHỐT (không cho chuyển tiếp qua CancelOrder) — hiện hệ thống chưa có luồng
	// "tạo lại payment intent cho đơn đã expired", nên KHÔNG mở "pending" ở đây để tránh CancelOrder
	// vô tình cho phép 1 hành động chưa có route/luồng nào hỗ trợ. Đây cũng là lý do CancelOrder
	// không double-release voucher sau khi đơn đã expired — chốt chặn có chủ đích, không phải may.
	"expired": {},
}

func (s *OrderService) isValidTransition(from, to string) bool {
	allowed, ok := validTransitions[from]
	if !ok {
		return false
	}
	for _, status := range allowed {
		if status == to {
			return true
		}
	}
	return false
}

// pendingOrderDefaultTTL: thời gian một đơn chưa thanh toán còn được giữ (quyết định sản phẩm
// 09/2026: 24h). Là NGUỒN DUY NHẤT cho 3 chỗ dùng cùng con số này, không viết tay `24 * time.Hour`
// ở nơi khác:
//   1. hạn của payment code khi tạo payment intent (CreatePaymentIntent, payment_service.go);
//   2. ExpiresAt hiển thị cho đơn "pending" ở toOrderResponse bên dưới;
//   3. ngưỡng lazy-sweep đơn "pending" chưa từng tạo intent (sweepExpiredHeldOrders, H3-01b).
const pendingOrderDefaultTTL = 24 * time.Hour

// afterOpenOrderCheckHook — seam CHỈ cho test race B4 (order_service_postgres_test.go): chạy ngay
// sau bước kiểm đơn trùng, trước khi ghi đơn. Test dùng nó để giữ nhiều request cùng đứng giữa
// "kiểm" và "ghi", nhờ vậy test đỏ chắc chắn nếu thiếu khoá advisory. Production luôn nil.
var afterOpenOrderCheckHook func()

// CouponRejection: mã giảm giá bị từ chối khi tạo đơn. Error() vẫn là "invalid coupon" và errors.Is(err, ErrCouponInvalid)
// vẫn đúng (web đang dịch theo câu này); Code cho biết nguyên nhân cụ thể (Discord bug-report: trước đây chỉ có
// ERR_CREATE_ORDER chung). Lỗi không thuộc luật voucher giữ mã chung ERR_COUPON_INVALID.
type CouponRejection struct {
	Code  string
	cause error
}

func (e *CouponRejection) Error() string        { return ErrCouponInvalid.Error() }
func (e *CouponRejection) Unwrap() error        { return e.cause }
func (e *CouponRejection) Is(target error) bool { return target == ErrCouponInvalid }

func newCouponRejection(cause error) *CouponRejection {
	code := "ERR_COUPON_INVALID"
	switch {
	case errors.Is(cause, ErrVoucherNotFoundByCode), errors.Is(cause, repository.ErrVoucherNotFound):
		code = "ERR_VOUCHER_NOT_FOUND"
	case errors.Is(cause, ErrVoucherInactive):
		code = "ERR_VOUCHER_INACTIVE"
	case errors.Is(cause, ErrVoucherNotStarted):
		code = "ERR_VOUCHER_NOT_STARTED"
	case errors.Is(cause, ErrVoucherExpired):
		code = "ERR_VOUCHER_EXPIRED"
	case errors.Is(cause, ErrVoucherMinPurchase):
		code = "ERR_VOUCHER_MIN_PURCHASE"
	case errors.Is(cause, ErrVoucherPaymentNotAllow):
		code = "ERR_VOUCHER_PAYMENT_METHOD"
	case errors.Is(cause, ErrVoucherUsageLimitExceeded):
		code = "ERR_VOUCHER_USAGE_LIMIT"
	case errors.Is(cause, ErrVoucherPerUserLimitExceeded):
		code = "ERR_VOUCHER_USER_LIMIT"
	case errors.Is(cause, ErrVoucherNotMoneyUnit):
		code = "ERR_VOUCHER_NOT_MONEY_UNIT"
	case errors.Is(cause, ErrVoucherNotApplicable):
		code = "ERR_VOUCHER_NOT_APPLICABLE"
	}
	return &CouponRejection{Code: code, cause: cause}
}

func (s *OrderService) CreateOrder(ctx context.Context, userID uuid.UUID, req dto.CreateOrderRequest) (*dto.OrderResponse, error) {
	return s.createOrder(ctx, userID, req, createOrderOptions{})
}

// createOrder: userID là chủ đơn = người học (ghi danh, xếp lớp, voucher, giỏ đều theo người này). opts.buyerID khác
// uuid.Nil khi người trả là người khác (phụ huynh mua cho con, xem order_parent_purchase.go).
func (s *OrderService) createOrder(ctx context.Context, userID uuid.UUID, req dto.CreateOrderRequest, opts createOrderOptions) (*dto.OrderResponse, error) {
	// H3-01b (review vòng 4): quét lazy — trước khi tạo đơn mới, chuyển các đơn pending/
	// processing CỦA USER ĐÓ đã quá hạn sang "expired" + hoàn used_count voucher đã reserve.
	// KHÔNG cần cron/worker riêng: mỗi lần user tạo đơn mới là một cơ hội dọn các đơn cũ CHÍNH
	// HỌ đã bỏ rơi (tạo đơn xong đóng tab, không bao giờ bấm thanh toán) — đặt NGAY ĐẦU hàm, TRƯỚC
	// bước tính usage_per_user (ValidateAndApplyVoucher bên dưới) để voucher vừa được giải
	// phóng có thể dùng lại được luôn trong CHÍNH lần tạo đơn này.
	//
	// M-04 (review vòng 4, quyết định team-lead vòng 5): TRƯỚC ĐÂY lỗi sweep chặn hẳn
	// CreateOrder (return err ngay) — review chỉ ra rủi ro thật: một đơn cũ "độc" (lỗi DB lặp
	// lại, constraint chưa nới trên DB triển khai chưa restart) khiến user KHÔNG tạo được đơn
	// mới nào, kể cả đơn không hề dùng voucher — sweep chỉ nên là "best-effort dọn dẹp", không
	// phải điều kiện tiên quyết để tạo đơn. Đổi thành LOG lỗi rồi ĐI TIẾP thay vì chặn — đơn mới
	// vẫn tạo được (voucher của đơn cũ bị bỏ rơi có thể tạm thời chưa được release, nhưng đó là
	// tình trạng "used_count treo" đã biết và chấp nhận được — xem M-07/câu hỏi treo — không tệ
	// bằng chặn đứng toàn bộ luồng tạo đơn của user).
	if err := s.sweepExpiredHeldOrders(ctx, userID); err != nil {
		log.Printf("[ORDER-SWEEP-WARN] user=%s sweep đơn hết hạn lỗi (không chặn tạo đơn mới): %v", userID, err)
	}

	// Idempotency (smoke test 11/09/2026): TRƯỚC ĐÂY req.IdempotencyKey được nhận nhưng KHÔNG
	// dùng ở đâu (ValidateIdempotencyKey cũ không có call site, bảng idempotency_keys luôn 0
	// dòng) — gửi lại cùng key tạo ra 2 đơn khác nhau. Giờ: cùng (user, key) trong TTL → trả lại
	// ĐÚNG đơn đã tạo; cùng key nhưng payload khác → ErrIdempotencyPayloadMismatch. Key được
	// "claim" TRONG transaction tạo đơn (claimIdempotencyKey) nhờ unique index (scope, key) nên
	// 2 request đồng thời cùng key chỉ có 1 đơn được commit.
	requestHash := createOrderRequestHash(userID, req)
	if replayed, err := s.findReplayedOrder(ctx, userID, req.IdempotencyKey, requestHash); err != nil {
		return nil, err
	} else if replayed != nil {
		if err := s.replayClassConflict(ctx, userID, req, replayed); err != nil {
			return nil, err
		}
		return replayed, nil
	}

	var courseIDs []uuid.UUID
	// selectedCourseIDs (item 26, review web vòng 1): khi client gửi kèm course_ids CÙNG với
	// source="cart" (chọn một phần giỏ hàng để checkout thay vì cả giỏ), nhớ lại tập đã CHỌN
	// để lúc dọn giỏ hàng chỉ xóa đúng các item này — trước đây CreateOrder BỎ QUA hoàn toàn
	// req.CourseIDs khi source="cart" (luôn lấy TOÀN BỘ giỏ hàng), khiến UI hiện giá của vài
	// khóa được chọn nhưng đơn tạo ra + số tiền chuyển khoản lại tính trên CẢ giỏ hàng.
	var selectedCourseIDs []uuid.UUID
	if len(req.CourseIDs) > 0 {
		selectedCourseIDs = make([]uuid.UUID, 0, len(req.CourseIDs))
		for _, idStr := range req.CourseIDs {
			id, err := uuid.Parse(idStr)
			if err != nil {
				return nil, errors.New("invalid course id")
			}
			selectedCourseIDs = append(selectedCourseIDs, id)
		}
	}

	cartPicks := map[uuid.UUID]uuid.UUID{} // course_id -> class_id đã chọn trong giỏ (chỉ source=cart)
	if req.Source == "cart" {
		cartItems, err := s.cartRepo.GetByUserID(ctx, userID)
		if err != nil {
			return nil, err
		}
		for _, it := range cartItems {
			// Lớp đã xoá mềm: Preload("Class") không tải được nên it.Class nil — coi như không chọn (không chặn checkout
			// bằng CLASS_NOT_OPEN cho một lựa chọn mà giỏ cũng đã không còn hiển thị).
			if it.ClassID != nil && it.Class != nil {
				cartPicks[it.CourseID] = *it.ClassID
			}
		}

		if len(selectedCourseIDs) > 0 {
			// Chỉ lấy các item trong giỏ TRÙNG với course_ids client chọn — không lấy cả giỏ.
			selectedSet := make(map[uuid.UUID]bool, len(selectedCourseIDs))
			for _, id := range selectedCourseIDs {
				selectedSet[id] = true
			}
			courseIDs = make([]uuid.UUID, 0, len(selectedCourseIDs))
			for _, item := range cartItems {
				if selectedSet[item.CourseID] {
					courseIDs = append(courseIDs, item.CourseID)
				}
			}
		} else {
			courseIDs = make([]uuid.UUID, 0, len(cartItems))
			for _, item := range cartItems {
				courseIDs = append(courseIDs, item.CourseID)
			}
		}
	} else if req.Source == "buy_now" {
		courseIDs = selectedCourseIDs
	} else {
		return nil, errors.New("invalid source")
	}

	if len(courseIDs) == 0 {
		return nil, errors.New("no courses selected")
	}

	// Get course details and calculate pricing
	courses, err := s.getCoursesByIDs(ctx, courseIDs)
	if err != nil {
		return nil, err
	}

	if len(courses) != len(courseIDs) {
		return nil, ErrCourseNotFound
	}
	// D4 (re-review vòng 2 PR #79): không mua được khoá chưa xuất bản (đơn 0đ ghi danh ngay).
	for i := range courses {
		if isPrivateCourseStatus(courses[i].Status) {
			return nil, ErrCourseNotFound
		}
	}
	// Review QA2 H2: khoá ngừng bán (archived) không bán nữa — cả buy_now lẫn giỏ hàng cũ còn khoá đó.
	for i := range courses {
		if isCourseNotForSale(courses[i].Status) {
			return nil, ErrCourseNotForSale
		}
		if err := ensureCoursePartnerActive(ctx, courses[i].ID); err != nil {
			return nil, err
		}
	}
	// Người học (con khi phụ huynh mua, hoặc chính học viên) đã học khoá này thì không tạo đơn, báo 409 sớm trước khi
	// chọn lớp/tính tiền/giữ voucher. Đặt SAU cổng trạng thái khoá để khoá nháp/ngừng bán vẫn trả 404/409 như cũ. Kiểm
	// lại trong transaction sau khoá advisory để chặn ghi danh xảy ra giữa chừng.
	if err := rejectEnrolledCourses(s.orderRepo.TxDB().WithContext(ctx), userID, courseIDs, opts.forChild); err != nil {
		return nil, err
	}

	// Chọn lớp (tuỳ chọn): kiểm TRƯỚC khi tính tiền/giữ voucher để lớp đầy/đóng báo lỗi 409/400 sớm, không tạo đơn.
	classPicks, err := s.resolveClassPicks(ctx, userID, courseIDs, cartPicks, req.ClassSelections)
	if err != nil {
		return nil, err
	}

	// Khoá học theo lớp chưa có lớp mở còn chỗ: không tạo đơn (cả cart lẫn buy_now). Khoá đã chọn lớp hợp lệ (ở trên) bỏ qua; lớp
	// đầy/đóng đã trả CLASS_FULL/CLASS_NOT_OPEN từ bước trước, nên lỗi lớp thắng.
	if s.classSelection != nil {
		for i := range courses {
			if classPicks[courses[i].ID] != nil {
				continue
			}
			if err := s.classSelection.EnsureCohortPurchasable(ctx, &courses[i]); err != nil {
				return nil, err
			}
		}
	}

	// Giá hiệu lực (khuyến mãi nếu có) — phải KHỚP tổng giỏ hàng (cart_service), xem
	// Course.EffectivePrice. Smoke test 11/09: giỏ 499.000đ nhưng đơn tính 999.000đ.
	subtotal := decimal.Zero
	for _, course := range courses {
		subtotal = subtotal.Add(course.EffectivePrice())
	}

	// item 24 (review web vòng 1): validate/áp mã giảm giá qua VOUCHERS thay vì COUPONS —
	// bảng coupons không còn route/handler nào tạo dữ liệu (đã grep xác nhận), web tra mã bằng
	// GET /vouchers/code/:code nên mã người dùng nhập luôn thuộc bảng vouchers. Giữ tên field
	// DTO "coupon_code" để không phá tương thích ngược với web (web vẫn gửi coupon_code).
	var voucher *model.Voucher
	discountAmount := decimal.Zero

	if req.CouponCode != "" {
		voucher, discountAmount, err = s.voucherService.ValidateAndApplyVoucher(ctx, req.CouponCode, userID, subtotal, "")
		if err != nil {
			// M-06 (review vòng 5): CHỈ đổi thông báo cho ĐÚNG nguyên nhân "voucher không áp
			// dụng được vì đơn 0đ" (errors.Is ErrVoucherNotApplicable + subtotal thật sự = 0) —
			// KHÔNG làm phẳng/đổi message cho mọi lỗi voucher khác (mã sai/hết hạn/hết lượt vẫn
			// trả ErrCouponInvalid như cũ, ngoài phạm vi M-06 được giao — xem M-05 "chưa làm").
			if errors.Is(err, ErrVoucherNotApplicable) && subtotal.IsZero() {
				return nil, ErrVoucherNotApplicableToFreeOrder
			}
			// QA2 F-02: nguyên nhân user hiểu và sửa được ("mã chỉ cho đơn đầu tiên") — không làm phẳng.
			// Ngoại lệ: user đặt lại đúng giỏ đang mở (đơn processing giữ voucher) thì vẫn phải nhận lỗi đơn
			// đang mở như trước F-02, không phải lỗi "đơn đầu tiên".
			if errors.Is(err, ErrVoucherFirstOrderOnly) {
				if openErr := s.openOrderConflict(userID, courseIDs, req.CouponCode); openErr != nil {
					return nil, openErr
				}
				return nil, ErrVoucherFirstOrderOnly
			}
			return nil, newCouponRejection(err)
		}
	}

	// Calculate tax (0% for now - can be configured)
	taxAmount := decimal.Zero

	// Calculate total
	totalAmount := subtotal.Sub(discountAmount).Add(taxAmount)
	if totalAmount.LessThan(decimal.Zero) {
		totalAmount = decimal.Zero
	}

	// Generate order number
	orderNumber := s.generateOrderNumber()

	// item 14 (review vòng 1): đơn 0đ (khóa miễn phí, hoặc voucher giảm 100%) đánh dấu
	// "completed" NGAY khi tạo — trước đây LUÔN đặt "pending" bất kể totalAmount, nhưng
	// enrollment chỉ được tạo trong CheckAndProcessPayment sau khi có giao dịch ngân hàng
	// khớp mã thanh toán, mà đơn 0đ không bao giờ có giao dịch ngân hàng nào cả -> học viên
	// không bao giờ được ghi danh dù web đã điều hướng sang trang "thành công".
	status := "pending"
	var paidAt *time.Time
	isFreeOrder := totalAmount.IsZero()
	if isFreeOrder {
		status = "completed"
		now := time.Now()
		paidAt = &now
	}

	// Create order
	order := &model.Order{
		ID:             uuid.New(),
		UserID:         userID,
		OrderNumber:    orderNumber,
		Subtotal:       subtotal,
		DiscountAmount: discountAmount,
		TaxAmount:      taxAmount,
		TotalAmount:    totalAmount,
		Currency:       "VND",
		Status:         status,
		PaidAt:         paidAt,
		CouponID:       nil,
		VoucherID:      nil,
		Notes:          nil,
	}

	if voucher != nil {
		order.VoucherID = &voucher.ID
	}
	if opts.buyerID != uuid.Nil {
		order.BuyerID = opts.buyerID
	}

	if req.Note != "" {
		order.Notes = &req.Note
	}

	// Create order items with price snapshot
	items := make([]model.OrderItem, 0, len(courses))
	for _, course := range courses {
		price := course.EffectivePrice()

		item := model.OrderItem{
			ID:             uuid.New(),
			CreatedAt:      time.Now(),
			OrderID:        order.ID,
			CourseID:       course.ID,
			Price:          price,
			DiscountAmount: decimal.Zero,
			FinalPrice:     price,
		}
		if class := classPicks[course.ID]; class != nil {
			item.ClassID = &class.ID
		}

		// Apply pro-rated discount
		if discountAmount.GreaterThan(decimal.Zero) && subtotal.GreaterThan(decimal.Zero) {
			item.DiscountAmount = price.Mul(discountAmount).Div(subtotal)
			item.FinalPrice = price.Sub(item.DiscountAmount)
		}

		items = append(items, item)
	}

	// Save order and items in transaction
	//
	// H2-06 (review vòng 3): TRƯỚC ĐÂY chỉ txRepo.Create(order) chạy trong transaction —
	// s.orderItemRepo/s.orderHistoryRepo dùng CONNECTION GỐC (không phải tx), nên lỗi ở bất kỳ
	// bước nào sau order_items/history KHÔNG rollback được order đã insert. Dựng orderItemRepo/
	// orderHistoryRepo TX-BOUND qua txRepo.TxDB() để toàn bộ order + order_items + history +
	// voucher used_count + (đơn 0đ) fulfillment CÙNG rollback nếu bất kỳ bước nào lỗi.
	var reusedOrderID uuid.UUID
	err = s.orderRepo.WithTransaction(func(txRepo *repository.OrderRepository) error {
		txDB := txRepo.TxDB()

		// B4 (QA vòng 2 N17): chặn mở nhiều đơn cùng lúc cho CÙNG khoá học. Phải kiểm TRONG
		// transaction và SAU một khoá theo user: nếu chỉ SELECT rồi INSERT, 2 request đồng thời
		// (double-click, 2 tab) cùng đọc "chưa có đơn" rồi cùng tạo. Khoá advisory theo user_id
		// tuần tự hoá riêng việc tạo đơn của 1 user, không khoá dòng users (tránh chặn các UPDATE
		// khác lên users) và tự nhả khi transaction kết thúc.
		if err := txDB.Exec("SELECT pg_advisory_xact_lock(hashtext(?))", "create_order:"+userID.String()).Error; err != nil {
			return err
		}
		var reuseID uuid.UUID
		var repriced *model.Order
		if opts.forChild {
			// Không tái dùng đơn đang mở của con: đơn đó do con (hoặc lần mua trước) tạo, phụ huynh trả nó ở tab Học phí.
			if err := rejectChildOpenOrders(txDB, userID, courseIDs); err != nil {
				return err
			}
			if err := rejectChildScheduleClashes(ctx, txDB, userID, courseIDs, classPicks, opts.clashes); err != nil {
				return err
			}
		} else {
			// Học viên tự mua: kiểm lại đã học SAU khoá advisory (giống nhánh phụ huynh), kể cả khi sắp trả lại đơn mở cũ
			// — đơn đó giờ chỉ là trả tiền cho khoá đã học.
			if err := rejectEnrolledCourses(txDB, userID, courseIDs, false); err != nil {
				return err
			}
			reuseID, repriced, err = findReusableOpenOrder(txDB, userID, courseIDs, req.CouponCode, totalAmount, discountAmount)
			if err != nil {
				return err
			}
		}
		if afterOpenOrderCheckHook != nil {
			afterOpenOrderCheckHook()
		}
		if reuseID != uuid.Nil {
			// Chỉ ghi lại lựa chọn lớp mới lên các mục của đơn cũ (lựa chọn của lần đặt này thắng); không đụng gì khác.
			reusedOrderID = reuseID
			return s.reapplyClassPicks(txDB, reuseID, courseIDs, classPicks)
		}
		if repriced != nil {
			// Review #76 MAJOR 1: đơn pending cũ cùng tập khoá nhưng số tiền đã lệch giá hiện tại
			// (giảng viên đổi giá/bật khuyến mãi, hoặc khoá chuyển miễn phí). Trả lại đơn cũ thì user
			// trả sai số tiền, nên huỷ nó NGAY TRONG transaction này (vẫn đang giữ advisory lock) rồi
			// tạo đơn mới theo giá hiện tại ở bên dưới. Đơn pending chưa có mã chuyển khoản nên huỷ an
			// toàn. UPDATE có điều kiện status='pending': CreatePaymentIntent không lấy advisory lock
			// này, nếu nó vừa chuyển đơn sang processing thì applied=false và ta trả 409 như đơn đang
			// thanh toán, không huỷ nhầm đơn đã có mã.
			applied, err := releaseOrderAndTransition(ctx, txRepo, s.voucherService, repriced, []string{"pending"}, "cancelled", "Giá khoá học đã thay đổi, đơn được thay bằng đơn mới theo giá hiện tại")
			if err != nil {
				return err
			}
			if !applied {
				return ErrOrderInProgress
			}
		}

		// C-01 (review vòng 5, phát hiện lại ở review vòng 5→6): khoá voucher + đếm
		// usage_per_user + reserve PHẢI chạy TRƯỚC txRepo.Create(order) — TRƯỚC ĐÂY khối này
		// nằm SAU Create(order), nên CountUserHeldOrders (chạy TRONG cùng transaction, thấy cả
		// ghi CHƯA commit của chính nó) đếm luôn CHÍNH đơn vừa insert, khiến usage_per_user=1
		// KHÔNG BAO GIỜ tạo được đơn đầu tiên (heldCount=1 >= usage_per_user=1 ngay lập tức).
		// Thứ tự đúng: lock → đếm → reserve → Create(order) → items → history.
		if voucher != nil {
			// I-02 (review vòng 5): khoá dòng voucher (SELECT ... FOR UPDATE) + đếm lại
			// usage_per_user TRONG transaction này, TRƯỚC ReserveVoucherUsage — đóng nốt TOCTOU
			// mà ValidateAndApplyVoucher (chạy NGOÀI transaction, ở trên) không tự đóng được: 2
			// request đồng thời của CÙNG user giờ tuần tự hoá qua lock hàng thay vì cùng đọc
			// heldCount cũ rồi cùng vượt qua.
			if err := s.voucherService.LockAndCheckUsagePerUser(ctx, txDB, voucher, userID); err != nil {
				return err
			}
			// H2-05 (review vòng 3): reserve used_count NGAY khi tạo đơn (áp dụng cho MỌI đơn có
			// voucher, không chỉ đơn 0đ) — trước đây chỉ tăng lúc đơn HOÀN TẤT
			// (completeOrderFulfillment), để hở khoảng trống: nhiều đơn "pending" cùng lúc dùng
			// chung 1 voucher có thể vượt usage_limit vì chưa ai bị trừ lúc tạo đơn. Hoàn lại ở
			// CancelOrder khi đơn bị hủy trước khi hoàn tất (và ở CheckAndProcessPayment khi mã
			// thanh toán hết hạn — M2-02).
			if err := s.voucherService.ReserveVoucherUsage(ctx, txDB, voucher.ID); err != nil {
				return err
			}
		}

		if err := txRepo.Create(order); err != nil {
			return err
		}

		orderItemRepoTx := repository.NewOrderItemRepository(txDB)
		if err := orderItemRepoTx.CreateBatch(items); err != nil {
			return err
		}

		// Create status history — item 14: đơn 0đ ghi thẳng ToStatus="completed" (khớp
		// order.Status vừa set ở trên), không phải "pending" cứng như trước.
		reason := "Order created"
		if isFreeOrder {
			reason = "Free order auto-completed (0đ)"
		}
		history := &model.OrderStatusHistory{
			ID:         uuid.New(),
			CreatedAt:  time.Now(),
			OrderID:    order.ID,
			FromStatus: "",
			ToStatus:   status,
			Reason:     reason,
		}
		orderHistoryRepoTx := repository.NewOrderStatusHistoryRepository(txDB)
		if err := orderHistoryRepoTx.Create(history); err != nil {
			return err
		}

		// Claim idempotency key trong CÙNG transaction — lỗi/đụng key thì rollback cả đơn.
		if req.IdempotencyKey != "" && s.idempotencyKeyRepo != nil {
			if err := claimIdempotencyKey(txDB, userID, req.IdempotencyKey, requestHash, order.ID); err != nil {
				return err
			}
		}

		// H2-03 (review vòng 3): đơn 0đ (khóa miễn phí/voucher giảm 100%) hoàn tất fulfillment
		// (enrollment + total_students) NGAY TRONG transaction này — lỗi ở đây rollback TOÀN BỘ
		// (order, items, history, voucher reserve) thay vì để lại đơn "completed" không có
		// enrollment như trước (fulfillment TRƯỚC ĐÂY chạy sau khi transaction đã commit).
		if isFreeOrder {
			enrollmentRepoTx := repository.NewEnrollmentRepository(txDB)
			courseRepoTx := repository.NewCourseRepository(txDB)
			if err := completeOrderFulfillment(ctx, txDB, enrollmentRepoTx, courseRepoTx, s.voucherService, items, order); err != nil {
				return err
			}
		}

		return nil
	})

	if err != nil {
		// Thua cuộc đua cùng key: request kia đã commit đơn — trả lại đúng đơn đó thay vì lỗi.
		if errors.Is(err, errIdempotencyKeyRace) {
			if replayed, rerr := s.findReplayedOrder(ctx, userID, req.IdempotencyKey, requestHash); rerr == nil && replayed != nil {
				if cerr := s.replayClassConflict(ctx, userID, req, replayed); cerr != nil {
					return nil, cerr
				}
				return replayed, nil
			}
		}
		return nil, err
	}

	if reusedOrderID != uuid.Nil {
		// Trả lại đơn pending cũ (idempotent). Vẫn dọn giỏ như khi tạo mới vì user đang đi tiếp
		// sang bước thanh toán đúng các khoá này.
		if err := s.clearCheckedOutCart(ctx, userID, req.Source, selectedCourseIDs); err != nil {
			return nil, err
		}
		return s.GetOrderByID(ctx, reusedOrderID, userID, false)
	}

	// Gắn Course (chỉ trong bộ nhớ, SAU khi đã commit) để response có course_name — items được
	// tạo theo đúng thứ tự courses ở trên.
	for i := range items {
		if i < len(courses) {
			items[i].Course = courses[i]
			items[i].Class = classPicks[courses[i].ID]
		}
	}

	// Xếp lớp cho đơn 0đ SAU commit (lỗi lớp không được rollback đơn đã ghi danh): xem class_selection_assign.go.
	// Chạy TRƯỚC khi dọn giỏ: dọn giỏ lỗi (vd ctx của request đã huỷ) trả lỗi ngay, và lúc đó retry cùng idempotency key chỉ
	// replay đơn đã có chứ không xếp lớp lại, nên học viên đã ghi danh mà không có lớp, không ai được báo.
	if isFreeOrder && s.classSelection != nil {
		s.classSelection.AssignOrderClasses(ctx, userID, order.ID, items)
	}
	// Đơn 0đ phụ huynh mua cho con hoàn tất ngay trong transaction (không qua đối soát): báo con và phụ huynh ở đây.
	// Đơn 0đ con tự đăng ký không có thông báo thanh toán (như trước).
	if isFreeOrder && order.BoughtForSomeoneElse() && s.completionNotifier != nil {
		for _, ev := range orderCompletionEvents(s.orderRepo.TxDB(), order, uuid.Nil, time.Now()) {
			s.completionNotifier.Notify(ev)
		}
	}

	// item 26 (review web vòng 1): chỉ xóa khỏi giỏ hàng đúng các course ĐÃ CHỌN — trước đây
	// luôn DeleteByUserID (xóa TOÀN BỘ giỏ) dù client chỉ chọn một phần. Không có course_ids
	// (checkout cả giỏ, hành vi mặc định cũ) vẫn xóa toàn bộ như trước.
	if err := s.clearCheckedOutCart(ctx, userID, req.Source, selectedCourseIDs); err != nil {
		log.Printf("[Order] %s: đơn đã commit nhưng dọn giỏ lỗi (lớp đã được xếp xong): %v", order.ID, err)
		return nil, err
	}

	// item 14/H2-03: fulfillment cho đơn 0đ giờ chạy BÊN TRONG transaction phía trên (cùng
	// order/items/history/voucher-reserve) — xem comment "H2-03" ở khối WithTransaction. Không
	// còn gọi completeOrderFulfillment ở đây (ngoài transaction) nữa.

	return s.toOrderResponse(order, items), nil
}

// GetOrderByID - Get order by ID
func (s *OrderService) GetOrderByID(ctx context.Context, orderID, actorUserID uuid.UUID, isAdmin bool) (*dto.OrderResponse, error) {
	order, err := s.orderRepo.GetByID(orderID)
	if err != nil {
		// QA6-A06: chỉ "không có dòng" mới là ErrOrderNotFound; lỗi DB phải lộ ra (admin trả 500) thay vì giả làm 404.
		if errors.Is(err, repository.ErrOrderNotFound) {
			return nil, ErrOrderNotFound
		}
		return nil, err
	}
	// H-06: chỉ chủ đơn hàng hoặc admin mới xem được — đơn hàng chứa thông tin nhạy cảm
	// (giá, mã giảm giá, phương thức thanh toán).
	if order.UserID != actorUserID && !isAdmin {
		return nil, ErrOrderForbidden
	}

	items, err := s.orderItemRepo.GetByOrderID(orderID)
	if err != nil {
		return nil, err
	}

	resp := s.toOrderResponse(order, items)
	if !isAdmin {
		hideInternalRefundFields(resp)
	}
	if s.classSelection != nil {
		// Không đọc được lớp thì vẫn trả đơn (các trường xếp lớp để null), chỉ log.
		if err := s.classSelection.DescribeOrderPlacements(ctx, order, items, resp.Items); err != nil {
			log.Printf("[Order] %s: không đọc được kết quả xếp lớp: %v", order.ID, err)
		}
	}
	// Đơn vẫn tồn tại khi đọc người mua lỗi (vd user bị xoá cứng): ghi log, để Buyer trống, không biến thành 404.
	if buyer, err := orderBuyerOf(ctx, s.orderRepo.TxDB(), order.UserID); err != nil {
		log.Printf("[Order] %s: không đọc được người mua %s: %v", order.ID, order.UserID, err)
	} else {
		resp.Buyer = buyer
	}
	if order.BoughtForSomeoneElse() {
		if payer, err := orderBuyerOf(ctx, s.orderRepo.TxDB(), order.BuyerID); err != nil {
			log.Printf("[Order] %s: không đọc được người trả %s: %v", order.ID, order.BuyerID, err)
		} else {
			resp.PurchasedBy = payer
		}
	}
	return resp, nil
}

// GetOrderByNumber - Get order by order number
func (s *OrderService) GetOrderByNumber(ctx context.Context, orderNumber string) (*dto.OrderResponse, error) {
	order, err := s.orderRepo.GetByOrderNumber(orderNumber)
	if err != nil {
		return nil, ErrOrderNotFound
	}

	items, err := s.orderItemRepo.GetByOrderID(order.ID)
	if err != nil {
		return nil, err
	}

	// Không có ngữ cảnh người gọi => coi như học viên, không lộ lý do hoàn tiền nội bộ.
	return hideInternalRefundFields(s.toOrderResponse(order, items)), nil
}

// GetUserOrders - Get orders for user with pagination
func (s *OrderService) GetUserOrders(ctx context.Context, userID uuid.UUID, page, limit int, status string) (*dto.OrderListResponse, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 10
	}

	orders, total, err := s.orderRepo.GetByUserID(userID, page, limit, status)
	if err != nil {
		return nil, err
	}

	// Một truy vấn history cho cả trang: lateRefundEligible gồm completed/refunded nên gọi từng đơn là N+1.
	lateSummaries := lateRefundSummaries(s.orderRepo.TxDB(), orders)
	orderResponses := make([]dto.OrderResponse, 0, len(orders))
	for i := range orders {
		// B2 (QA vòng 2 N3): trước đây `items, _ :=` nuốt lỗi, trả đơn không có dòng nào như thể
		// đơn rỗng. Lỗi đọc DB phải nổi lên thành 500 thay vì dữ liệu sai.
		items, err := s.orderItemRepo.GetByOrderID(orders[i].ID)
		if err != nil {
			return nil, err
		}
		// Danh sách "đơn của tôi" luôn là góc nhìn học viên: ẩn lý do hoàn tiền nội bộ.
		orderResponses = append(orderResponses, *hideInternalRefundFields(s.toOrderResponseWith(&orders[i], items, lateSummaries[orders[i].ID])))
	}

	totalPages := int(total) / limit
	if int(total)%limit > 0 {
		totalPages++
	}

	return &dto.OrderListResponse{
		Orders:     orderResponses,
		TotalCount: total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}, nil
}

func (s *OrderService) CancelOrder(ctx context.Context, userID, orderID uuid.UUID, isAdmin bool, reason string) error {
	order, err := s.orderRepo.GetByID(orderID)
	if err != nil {
		return ErrOrderNotFound
	}

	// H-06: chỉ chủ đơn hàng hoặc admin mới hủy được.
	if order.UserID != userID && !isAdmin {
		return ErrOrderForbidden
	}
	// Đơn phụ huynh mua cho con: con xem và trả được nhưng không huỷ; phụ huynh huỷ qua CancelOrderAsPurchaser.
	if !isAdmin && order.BoughtForSomeoneElse() {
		return ErrParentCreatedOrder
	}
	return s.cancelLoadedOrder(ctx, order, orderID, reason)
}

// cancelLoadedOrder: phần huỷ chung sau khi đã kiểm quyền (chủ đơn/admin, hoặc phụ huynh đã đặt đơn cho con).
func (s *OrderService) cancelLoadedOrder(ctx context.Context, order *model.Order, orderID uuid.UUID, reason string) error {
	var err error

	// Review #76 vòng 3 MAJOR 3 (quyết định chủ dự án): đơn processing đã có mã chuyển khoản có thể
	// đã được trả tiền. TRƯỚC ĐÂY huỷ thẳng sang cancelled, tiền mất dấu vết. Giờ đối chiếu ngân hàng
	// trước: có tiền khớp → đơn hoàn tất, từ chối huỷ; ngân hàng lỗi hoặc đang trong ân hạn → từ
	// chối (ErrPaymentVerificationPending). Sau đối chiếu đọc lại đơn vì trạng thái có thể đã đổi.
	if order.Status == "processing" && hasPaymentCode(order) {
		if s.paymentReconciler == nil {
			return ErrPaymentVerificationPending
		}
		if err := s.paymentReconciler.ReconcileBeforeCancel(ctx, order.ID); err != nil {
			return err
		}
		if order, err = s.orderRepo.GetByID(orderID); err != nil {
			return ErrOrderNotFound
		}
		if err := closedOrderCancelError(order.Status); err != nil {
			return err
		}
	}

	if !s.isValidTransition(order.Status, "cancelled") {
		return ErrInvalidStateTransition
	}

	var applied bool
	err = s.orderRepo.WithTransaction(func(txRepo *repository.OrderRepository) error {
		var txErr error
		// M3-02/H3-01c (review vòng 4): releaseOrderAndTransition dùng UPDATE CÓ ĐIỀU KIỆN
		// (WHERE status = order.Status vừa đọc ở trên) + kiểm RowsAffected — chặn race 2 request
		// đồng thời (2 tab bấm "Hủy đơn", hoặc 1 tab hủy + 1 tab poll trúng lúc mã hết hạn) cùng
		// vượt qua isValidTransition() (đọc TRƯỚC transaction, có thể đã stale) và cùng gọi
		// ReleaseVoucherUsage — trước đây UpdateStatus/UpdateStatusWithTx chạy VÔ ĐIỀU KIỆN nên
		// cả 2 request đều "thắng", trừ used_count 2 lần cho 1 lần reserve.
		applied, txErr = releaseOrderAndTransition(ctx, txRepo, s.voucherService, order, []string{order.Status}, "cancelled", reason)
		return txErr
	})
	if err != nil {
		return err
	}
	if !applied {
		// RowsAffected == 0: trạng thái order đã đổi (bởi request khác) kể từ lúc đọc ở trên.
		// Review #76 vòng 4 C: đua với hoàn tất thanh toán — đọc lại để báo đúng (đã thanh toán /
		// hết hạn) thay vì lỗi chung.
		if fresh, rerr := s.orderRepo.GetByID(orderID); rerr == nil {
			if err := closedOrderCancelError(fresh.Status); err != nil {
				return err
			}
		}
		return ErrInvalidStateTransition
	}
	return nil
}

// closedOrderCancelError — huỷ một đơn vừa được đối chiếu sang trạng thái cuối: completed →
// ErrPaymentAlreadyDone (409 ERR_ORDER_ALREADY_PAID), expired → ErrOrderExpired (409). nil = không
// thuộc 2 trường hợp này.
func closedOrderCancelError(status string) error {
	switch status {
	case "completed":
		return ErrPaymentAlreadyDone
	case "expired":
		return ErrOrderExpired
	}
	return nil
}

// releaseOrderAndTransition (H3-01c/M3-02, review vòng 4): chuyển order sang targetStatus bằng
// UPDATE CÓ ĐIỀU KIỆN (status hiện tại phải nằm trong fromStatuses) + kiểm RowsAffected — chỉ
// ghi history + release voucher NẾU RowsAffected == 1 (đúng 1 request "thắng" cuộc đua chuyển
// trạng thái). Dùng chung cho CancelOrder (chuyển "cancelled"), OrderService.CreateOrder's lazy
// sweep VÀ PaymentService.CheckAndProcessPayment's nhánh hết hạn mã thanh toán (cả hai chuyển
// "expired") — tránh 3 nơi tự viết lại cùng 1 pattern UPDATE-có-điều-kiện rồi lệch nhau (đúng
// bài học M3-05 review vòng 4: 3 bản sao điều kiện usage_limit đã lệch nhau vì copy tay).
// applied=false nghĩa là KHÔNG có gì thay đổi (status đã bị request khác đổi trước) — caller tự
// quyết định coi đó là lỗi (CancelOrder) hay bỏ qua êm (sweep/expire, best-effort).
func releaseOrderAndTransition(
	ctx context.Context,
	txRepo *repository.OrderRepository,
	voucherService VoucherServiceInterface,
	order *model.Order,
	fromStatuses []string,
	targetStatus string,
	reason string,
) (applied bool, err error) {
	txDB := txRepo.TxDB()

	result := txDB.Model(&model.Order{}).
		Where("id = ? AND status IN ?", order.ID, fromStatuses).
		Update("status", targetStatus)
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}

	history := &model.OrderStatusHistory{
		ID:         uuid.New(),
		CreatedAt:  time.Now(),
		OrderID:    order.ID,
		FromStatus: order.Status,
		ToStatus:   targetStatus,
		Reason:     reason,
	}
	orderHistoryRepoTx := repository.NewOrderStatusHistoryRepository(txDB)
	if err := orderHistoryRepoTx.Create(history); err != nil {
		return false, err
	}

	if order.VoucherID != nil && voucherService != nil {
		if err := voucherService.ReleaseVoucherUsage(ctx, txDB, *order.VoucherID); err != nil {
			return false, err
		}
	}

	return true, nil
}

// H2-06 vòng 3b: CompleteOrder (flow COUPON cũ, dùng payment_method/transaction_id nhận trực
// tiếp thay vì đi qua PaymentService/gRPC) đã bị XÓA — grep xác nhận 0 caller (interface, handler,
// test) ở cả vòng 1/2/3, dùng flow coupons đã deprecated (bảng "coupons" không còn route/handler
// nào tạo dữ liệu — xem comment couponRepo phía trên), và có cùng lớp lỗi H2-04
// (GetByUserAndCourse có scope + Create vô điều kiện, không IncrementTotalStudents) như
// completeOrderFulfillment TRƯỚC KHI được sửa ở vòng 3. Quyết định team-lead vòng 3b: xóa hẳn
// thay vì sửa code chết. Luồng thật đi qua PaymentService.CheckAndProcessPayment.

// ===== Idempotency cho CreateOrder =====
// Thay cho ValidateIdempotencyKey cũ (không có call site, ResponseBody không bao giờ được ghi).
// Key lưu dạng "<user_id>:<key>" trong scope "create_order" để 2 user gửi trùng key không đụng
// nhau; ResponseBody = order.ID để replay trả lại đúng đơn. TTL = pendingOrderDefaultTTL.

const idempotencyScopeCreateOrder = "create_order"

// errIdempotencyKeyRace: sentinel nội bộ — key đã bị request đồng thời khác claim (unique index
// idx_idempotency_scope_key). CreateOrder bắt lỗi này để trả lại đơn của request thắng cuộc.
var errIdempotencyKeyRace = errors.New("idempotency key already claimed by a concurrent request")

func idempotencyScopedKey(userID uuid.UUID, key string) string {
	return userID.String() + ":" + key
}

// createOrderRequestHash — hash payload để phát hiện "cùng key nhưng nội dung khác".
func createOrderRequestHash(userID uuid.UUID, req dto.CreateOrderRequest) string {
	ids := append([]string(nil), req.CourseIDs...)
	sort.Strings(ids)
	parts := []string{userID.String(), req.Source, strings.Join(ids, ","), req.CouponCode}
	if len(req.ClassSelections) > 0 { // chỉ thêm khi có chọn lớp: hash của request cũ giữ nguyên
		picks := make([]string, 0, len(req.ClassSelections))
		for _, sel := range req.ClassSelections {
			picks = append(picks, sel.CourseID.String()+":"+sel.ClassID.String())
		}
		sort.Strings(picks)
		parts = append(parts, strings.Join(picks, ","))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

// findReplayedOrder trả về đơn đã tạo trước đó cho (user, key) nếu key còn hạn; nil nếu chưa có
// hoặc đã hết hạn; ErrIdempotencyPayloadMismatch nếu cùng key mà payload khác.
func (s *OrderService) findReplayedOrder(ctx context.Context, userID uuid.UUID, key, requestHash string) (*dto.OrderResponse, error) {
	if key == "" || s.idempotencyKeyRepo == nil {
		return nil, nil
	}
	idem, err := s.idempotencyKeyRepo.GetByScopeAndKey(idempotencyScopeCreateOrder, idempotencyScopedKey(userID, key))
	if err != nil {
		if errors.Is(err, repository.ErrIdempotencyKeyNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if time.Now().After(idem.ExpiresAt) {
		return nil, nil
	}
	if idem.RequestHash != requestHash {
		return nil, ErrIdempotencyPayloadMismatch
	}
	orderID, err := uuid.Parse(idem.ResponseBody)
	if err != nil {
		return nil, nil
	}
	return s.GetOrderByID(ctx, orderID, userID, false)
}

// claimIdempotencyKey ghi key TRONG transaction tạo đơn. Key cũ đã hết hạn được dọn trước để
// client có thể dùng lại key sau TTL; đụng unique index → errIdempotencyKeyRace.
func claimIdempotencyKey(txDB *gorm.DB, userID uuid.UUID, key, requestHash string, orderID uuid.UUID) error {
	scoped := idempotencyScopedKey(userID, key)
	now := time.Now()
	if err := txDB.Where("scope = ? AND key = ? AND expires_at < ?", idempotencyScopeCreateOrder, scoped, now).
		Delete(&model.IdempotencyKey{}).Error; err != nil {
		return err
	}
	rec := &model.IdempotencyKey{
		ID:           uuid.New(),
		CreatedAt:    now,
		Key:          scoped,
		Scope:        idempotencyScopeCreateOrder,
		RequestHash:  requestHash,
		ResponseCode: 201,
		ResponseBody: orderID.String(),
		ExpiresAt:    now.Add(pendingOrderDefaultTTL),
		UserID:       &userID,
	}
	if err := repository.NewIdempotencyKeyRepository(txDB).Create(rec); err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return errIdempotencyKeyRace
		}
		return err
	}
	return nil
}

// sweepExpiredHeldOrders (H3-01b, review vòng 4) — xem comment gọi ở đầu CreateOrder. Mỗi đơn
// quá hạn được chuyển "expired" trong TRANSACTION RIÊNG (không gộp chung 1 transaction cho cả
// batch) qua releaseOrderAndTransition — 1 đơn lỗi/đã bị request khác xử lý trước (applied=false,
// bỏ qua êm) không chặn việc dọn các đơn còn lại trong batch.
func (s *OrderService) sweepExpiredHeldOrders(ctx context.Context, userID uuid.UUID) error {
	staleOrders, err := s.orderRepo.GetExpiredHeldOrdersForUser(userID, pendingOrderDefaultTTL)
	if err != nil {
		return err
	}
	for i := range staleOrders {
		order := &staleOrders[i]
		// Re-review #76 vòng 2 (MAJOR, tiền): đơn "processing" đã có mã chuyển khoản có thể đã được
		// trả TRONG hạn mà chưa ai đối chiếu. OrderService không có gRPC ngân hàng nên KHÔNG tự chốt
		// expired ở đây (trước đây chốt im lặng, rồi nút "Tạo đơn mới" dẫn tới trả lần 2). Đơn này
		// được chốt qua PaymentService.CheckAndProcessPayment (đối chiếu lần cuối). Trong lúc chờ, nó
		// CHẶN tạo đơn mới cùng khoá (paymentVerificationHold, review vòng 4).
		if order.Status == "processing" && order.PaymentTransactionID != nil && *order.PaymentTransactionID != "" {
			continue
		}
		if err := s.orderRepo.WithTransaction(func(txRepo *repository.OrderRepository) error {
			_, txErr := releaseOrderAndTransition(ctx, txRepo, s.voucherService, order, []string{order.Status}, "expired", "Order expired (lazy sweep on new order creation)")
			return txErr
		}); err != nil {
			return err
		}
	}
	return nil
}

// Helper functions

func (s *OrderService) generateOrderNumber() string {
	timestamp := time.Now().Format("20060102150405")
	randomBytes := make([]byte, 4)
	rand.Read(randomBytes)
	randomHex := hex.EncodeToString(randomBytes)
	return fmt.Sprintf("ORD%s%s", timestamp, randomHex)
}

func (s *OrderService) getCoursesByIDs(ctx context.Context, ids []uuid.UUID) ([]model.Course, error) {
	var courses []model.Course
	for _, id := range ids {
		course, err := s.courseRepo.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		// CourseRepository.GetByID trả (nil, nil) khi không tìm thấy — trước đây *course panic.
		if course == nil {
			return nil, ErrCourseNotFound
		}
		courses = append(courses, *course)
	}
	return courses, nil
}

func (s *OrderService) toOrderResponse(order *model.Order, items []model.OrderItem) *dto.OrderResponse {
	return s.toOrderResponseWith(order, items, lateRefundSummaryOf(s.orderRepo.TxDB(), order))
}

// toOrderResponseWith — như toOrderResponse nhưng nhận sẵn lateSummary, để danh sách đơn gom MỘT truy vấn
// history cho cả trang (lateRefundSummaries) thay vì một truy vấn mỗi đơn.
func (s *OrderService) toOrderResponseWith(order *model.Order, items []model.OrderItem, lateSummary lateRefundSummary) *dto.OrderResponse {
	itemResponses := make([]dto.OrderItemResponse, 0, len(items))
	for _, item := range items {
		itemResponses = append(itemResponses, dto.OrderItemResponse{
			ID:             item.ID,
			CourseID:       item.CourseID,
			CourseName:     item.Course.Title, // preload "Items.Course" ở repository; CreateOrder gắn tay
			Price:          item.Price,
			DiscountAmount: item.DiscountAmount,
			FinalPrice:     item.FinalPrice,
			ClassID:        item.ClassID,
			ClassName:      ClassNameOf(item.Class),
		})
	}

	needRefund, lateRefundedAt := lateRefundStateOf(lateSummary)
	response := &dto.OrderResponse{
		ID:             order.ID,
		OrderNumber:    order.OrderNumber,
		Subtotal:       order.Subtotal,
		DiscountAmount: order.DiscountAmount,
		TaxAmount:      order.TaxAmount,
		TotalAmount:    order.TotalAmount,
		Currency:       order.Currency,
		Status:         order.Status,
		PaymentMethod:  order.PaymentMethod,
		PaymentGateway: order.PaymentGateway,
		PaidAt:         order.PaidAt,
		CouponID:       order.CouponID,
		Notes:          order.Notes,
		Items:          itemResponses,
		// B1 (QA vòng 2 N2): trước đây gán time.Now() nên "ngày tạo" đổi theo mỗi lần đọc.
		CreatedAt:            order.CreatedAt,
		ExpiresAt:            orderHoldExpiresAt(order),
		PaymentCodeIssued:    order.Status != "completed" && hasPaymentCode(order),
		RefundNeeded:         needRefund,
		LateRefundedAt:       lateRefundedAt,
		LateRefunds:          lateRefundDTO(lateSummary),
		RefundReason:         order.RefundReason,
		RefundTransactionRef: order.RefundTransactionRef,
		RefundedAt:           order.RefundedAt,
		PurchaserID:          order.BuyerID,
		BeneficiaryUserID:    order.BeneficiaryUserID,
		PurchasedByParent:    order.BoughtForSomeoneElse(),
	}

	return response
}

// orderHoldExpiresAt — hạn giữ đơn còn mở, tính từ dữ liệu ĐÃ LƯU nên đọc bao nhiêu lần cũng ra
// cùng một giá trị. B1 (QA vòng 2): trước đây là now()+24h lúc render, tức hạn tự lùi mỗi lần
// đọc và không khớp mốc lazy-sweep thật (GetExpiredHeldOrdersForUser). Hai mốc ở đây khớp đúng
// điều kiện sweep: processing có mã thanh toán thì hết hạn theo payment_code_expired_at, còn
// pending chưa mở phiên thanh toán thì theo created_at + pendingOrderDefaultTTL.
func orderHoldExpiresAt(order *model.Order) *time.Time {
	switch order.Status {
	case "processing":
		return order.PaymentCodeExpiredAt
	case "pending":
		if order.PaymentCodeExpiredAt != nil {
			return order.PaymentCodeExpiredAt
		}
		expiresAt := order.CreatedAt.Add(pendingOrderDefaultTTL)
		return &expiresAt
	}
	return nil
}

// findReusableOpenOrder (B4) — chạy TRONG transaction tạo đơn, sau khoá advisory theo user.
// Trả về:
//   - uuid.Nil, nil: user không có đơn còn hạn nào chứa các khoá này, được tạo đơn mới;
//   - id, nil, nil: đúng 1 đơn "pending" còn hạn có ĐÚNG tập khoá này, cả đơn cũ lẫn yêu cầu mới
//     đều không dùng mã giảm giá, VÀ số tiền (total + discount) khớp giá vừa tính, nên trả lại đơn
//     đó (user trả đúng giá đang thấy);
//   - uuid.Nil, order, nil: như trên nhưng số tiền đã LỆCH giá hiện tại (review #76 MAJOR 1: giá
//     đổi, khuyến mãi bật/tắt, khoá chuyển miễn phí). Caller huỷ đơn này trong cùng transaction
//     rồi tạo đơn mới; không trả lại vì user sẽ trả giá cũ;
//   - ErrOrderInProgress: các trường hợp còn lại. Đơn "processing" đã có mã chuyển khoản gắn với
//     số tiền cũ, còn đơn khác tập khoá/có voucher mà trả lại thì user sẽ trả sai số tiền mình
//     vừa chọn, nên buộc user tiếp tục hoặc huỷ đơn cũ một cách tường minh.
//
// Đơn đã quá hạn (cùng điều kiện với GetExpiredHeldOrdersForUser) không tính, vì lazy-sweep đầu
// CreateOrder chỉ là best-effort và có thể đã lỗi. NGOẠI TRỪ (review #76 vòng 3 MAJOR 2, quyết định
// chủ dự án): đơn "processing" đã có mã chuyển khoản vẫn tính dù mã đã hết hạn, vì nó CHƯA được đối
// chiếu ngân hàng (sweep bỏ qua nó) và có thể đã được trả tiền. Tạo đơn mới cùng khoá lúc này dẫn
// tới trả lần 2 (qua "Mua ngay"/checkout). Vòng 4: đơn này (và đơn có mã vừa huỷ) bị
// paymentVerificationHold chặn trước với ErrPreviousOrderVerifying (409 ERR_PAYMENT_VERIFYING);
// hết chặn khi đối chiếu xong (completed/expired) hoặc hết 30 phút sau khi huỷ (QA5 S5-03: tính từ lúc huỷ).
// openOrderConflict trả đúng lỗi mà bước dùng-lại-đơn-đang-mở của CreateOrder sẽ trả (ErrOrderInProgress,
// ErrPreviousOrderVerifying) cho yêu cầu này, nil nếu không có đơn đang mở nào cản đường.
func (s *OrderService) openOrderConflict(userID uuid.UUID, courseIDs []uuid.UUID, couponCode string) error {
	var conflict error
	err := s.orderRepo.WithTransaction(func(txRepo *repository.OrderRepository) error {
		_, _, conflict = findReusableOpenOrder(txRepo.TxDB(), userID, courseIDs, couponCode, decimal.Zero, decimal.Zero)
		return nil
	})
	if err != nil {
		return err
	}
	return conflict
}

func findReusableOpenOrder(txDB *gorm.DB, userID uuid.UUID, courseIDs []uuid.UUID, couponCode string, totalAmount, discountAmount decimal.Decimal) (uuid.UUID, *model.Order, error) {
	now := time.Now()
	if held, err := paymentVerificationHold(txDB, userID, courseIDs, now); err != nil {
		return uuid.Nil, nil, err
	} else if held != nil {
		return uuid.Nil, nil, held
	}
	var open []model.Order
	err := txDB.
		Where("user_id = ? AND status IN ('pending','processing')", userID).
		Where("(status = 'processing' AND payment_transaction_id IS NOT NULL AND payment_transaction_id <> '') OR (payment_code_expired_at IS NOT NULL AND payment_code_expired_at >= ?) OR (payment_code_expired_at IS NULL AND created_at >= ?)",
			now, now.Add(-pendingOrderDefaultTTL)).
		Where("EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = orders.id AND oi.course_id IN ?)", courseIDs).
		Find(&open).Error
	if err != nil {
		return uuid.Nil, nil, err
	}
	if len(open) == 0 {
		return uuid.Nil, nil, nil
	}
	if len(open) > 1 {
		return uuid.Nil, nil, ErrOrderInProgress
	}
	order := open[0]
	// Đơn phụ huynh đặt cho người học: chỉ trả lại nguyên đơn; mọi trường hợp khác báo rõ là đơn của phụ huynh.
	inProgress := ErrOrderInProgress
	if order.BoughtForSomeoneElse() {
		inProgress = ErrParentOrderPending
	}
	if order.Status != "pending" || order.VoucherID != nil || couponCode != "" {
		return uuid.Nil, nil, inProgress
	}
	var itemCourseIDs []uuid.UUID
	if err := txDB.Model(&model.OrderItem{}).Where("order_id = ?", order.ID).Pluck("course_id", &itemCourseIDs).Error; err != nil {
		return uuid.Nil, nil, err
	}
	if !sameCourseSet(itemCourseIDs, courseIDs) {
		return uuid.Nil, nil, inProgress
	}
	// Đơn phụ huynh đặt cho người học: người học được trả nguyên đơn đó, không được đổi giá/voucher của phụ huynh.
	if order.BoughtForSomeoneElse() && (!order.TotalAmount.Equal(totalAmount) || !order.DiscountAmount.Equal(discountAmount)) {
		return uuid.Nil, nil, ErrParentOrderPending
	}
	// So bằng Equal (giá trị), không so chuỗi: decimal đọc từ numeric(12,2) có thể mang scale khác
	// decimal vừa tính (499000.00 vs 499000) dù cùng số tiền.
	if !order.TotalAmount.Equal(totalAmount) || !order.DiscountAmount.Equal(discountAmount) {
		return uuid.Nil, &order, nil
	}
	return order.ID, nil, nil
}

// paymentVerificationHold (review #76 vòng 4, quyết định chủ dự án; QA5 S5-03 đổi mốc huỷ) — user có đơn
// ĐÃ CẤP MÃ chứa một trong các khoá này mà chưa được coi là "chắc chắn không có tiền":
//   - processing có mã đã hết hạn (đang đối chiếu: ân hạn 30 phút, hoặc ngân hàng lỗi tới khi
//     reconcileIssuedOrder chốt expired sau unverifiedExpiryAfter);
//   - cancelled có mã, còn trong paymentReconcileGracePeriod TÍNH TỪ LÚC HUỶ (không tính từ hạn mã:
//     mã sống 24 giờ nên trước đây đơn huỷ chặn mua lại ~24,5 giờ, trái comment "30 phút sau khi huỷ").
// Tạo đơn mới cùng khoá lúc này dẫn tới trả lần 2, nên CreateOrder trả 409 ERR_PAYMENT_VERIFYING.
// Mốc huỷ lấy từ history to_status='cancelled' (bảng orders không có cột riêng), thiếu thì updated_at.
// Trả nil khi không bị chặn; lỗi trả về mang RetryAfterAt khi CHỈ có đơn huỷ chặn (contract C2).
func paymentVerificationHold(txDB *gorm.DB, userID uuid.UUID, courseIDs []uuid.UUID, now time.Time) (*previousOrderVerifyingError, error) {
	withCode := func() *gorm.DB {
		return txDB.Model(&model.Order{}).
			Where("user_id = ? AND payment_transaction_id IS NOT NULL AND payment_transaction_id <> ''", userID).
			Where("EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = orders.id AND oi.course_id IN ?)", courseIDs)
	}
	var processing int64
	if err := withCode().
		Where("status = 'processing' AND (payment_code_expired_at IS NULL OR payment_code_expired_at < ?)", now).
		Count(&processing).Error; err != nil {
		return nil, err
	}
	if processing > 0 {
		return &previousOrderVerifyingError{}, nil
	}

	var latestCancel struct{ At *time.Time }
	if err := withCode().
		Where("status = 'cancelled'").
		Where("COALESCE((SELECT MAX(h.created_at) FROM order_status_histories h WHERE h.order_id = orders.id AND h.to_status = 'cancelled'), orders.updated_at) > ?",
			now.Add(-paymentReconcileGracePeriod)).
		Select("MAX(COALESCE((SELECT MAX(h.created_at) FROM order_status_histories h WHERE h.order_id = orders.id AND h.to_status = 'cancelled'), orders.updated_at)) AS at").
		Scan(&latestCancel).Error; err != nil {
		return nil, err
	}
	if latestCancel.At == nil {
		return nil, nil
	}
	retryAfter := latestCancel.At.Add(paymentReconcileGracePeriod)
	return &previousOrderVerifyingError{RetryAfterAt: &retryAfter}, nil
}

func sameCourseSet(a, b []uuid.UUID) bool {
	setA := make(map[uuid.UUID]struct{}, len(a))
	for _, id := range a {
		setA[id] = struct{}{}
	}
	setB := make(map[uuid.UUID]struct{}, len(b))
	for _, id := range b {
		setB[id] = struct{}{}
	}
	if len(setA) != len(setB) {
		return false
	}
	for id := range setB {
		if _, ok := setA[id]; !ok {
			return false
		}
	}
	return true
}

// clearCheckedOutCart — item 26: nguồn "cart" chỉ xoá khỏi giỏ đúng các khoá đã chọn; không gửi
// course_ids (checkout cả giỏ) thì xoá toàn bộ giỏ. Nguồn "buy_now" không đụng giỏ.
func (s *OrderService) clearCheckedOutCart(ctx context.Context, userID uuid.UUID, source string, selectedCourseIDs []uuid.UUID) error {
	if source != "cart" {
		return nil
	}
	if len(selectedCourseIDs) == 0 {
		return s.cartRepo.DeleteByUserID(ctx, userID)
	}
	for _, courseID := range selectedCourseIDs {
		if err := s.cartRepo.Delete(ctx, userID, courseID); err != nil {
			return err
		}
	}
	return nil
}
