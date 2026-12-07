package service

// order_parent_purchase.go — phụ huynh mua khoá cho con (POST /parent/children/:id/orders). Đơn thuộc về CON (user_id =
// beneficiary_user_id = con) nên ghi danh, xếp lớp, voucher theo người học, "Đơn hàng của tôi" của con, tab Học phí và
// đối soát ngân hàng chạy đúng các luồng sẵn có. Chỉ khác: buyer_id = phụ huynh, và không tái dùng đơn đang mở của con
// (chặn trùng thay vì trả lại đơn của người khác).

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// createOrderOptions: biến thể của CreateOrder. Giá trị rỗng = học viên tự mua (hành vi cũ).
type createOrderOptions struct {
	// buyerID: người trả đơn khi khác chủ đơn (phụ huynh). uuid.Nil = chủ đơn tự trả.
	buyerID uuid.UUID
	// forChild: phụ huynh mua cho con: con đã học khoá hoặc đang có đơn mở cho khoá thì chặn, không tái dùng đơn đang mở.
	forChild bool
	// clashes: kiểm lớp chọn không trùng giờ với lớp con đang học, lớp đã chọn ở đơn mở khác và các lớp khác trong
	// cùng đơn. Chạy trong transaction, sau khoá advisory theo người học.
	clashes scheduleClashFinder
}

const (
	// ChildAlreadyEnrolledCode: người học (con, hoặc chính học viên tự mua) đã học khoá này (409). Lỗi mang
	// ErrAlreadyEnrolled (errors.Is). Cùng mã với giỏ hàng (cart_service AddToCart).
	ChildAlreadyEnrolledCode = "ERR_ALREADY_ENROLLED"
	// ChildOrderOpenCode: con đang có đơn chưa thanh toán chứa khoá này (409); phụ huynh trả đơn đó ở tab Học phí.
	ChildOrderOpenCode = "ERR_CHILD_ORDER_OPEN"
)

// ErrParentCreatedOrder: con (chủ đơn) huỷ đơn phụ huynh đã đặt cho mình. Con vẫn xem và thanh toán được.
var ErrParentCreatedOrder = apperr.ForbiddenCode("ERR_ORDER_CREATED_BY_PARENT",
	"Đơn này do phụ huynh tạo, nhờ phụ huynh huỷ nếu muốn tự mua. Bạn vẫn có thể thanh toán đơn.")

// ErrParentOrderPending: con tự mua khoá mà phụ huynh đã đặt đơn chờ thanh toán cho khoá đó, và không trả lại nguyên đơn
// được (khác voucher, giá đã đổi, đơn đang xử lý...). Vẫn là ErrOrderInProgress (errors.Is) nên mã lỗi giữ nguyên;
// handler thêm created_by_parent để web nói rõ ai huỷ được đơn.
var ErrParentOrderPending error = parentOrderPendingError{}

type parentOrderPendingError struct{}

func (parentOrderPendingError) Error() string {
	return "Đơn này do phụ huynh tạo, nhờ phụ huynh huỷ nếu muốn tự mua."
}
func (parentOrderPendingError) Unwrap() error { return ErrOrderInProgress }

// CancelOrderAsPurchaser: phụ huynh huỷ đơn CHÍNH MÌNH đã đặt cho con (gọi sau khi đã kiểm liên kết). Đơn không phải
// của con: 404; đơn con tự tạo hoặc phụ huynh khác đặt: 403 (phụ huynh không huỷ thay con).
func (s *OrderService) CancelOrderAsPurchaser(ctx context.Context, parentID, childID, orderID uuid.UUID, reason string) error {
	order, err := s.orderRepo.GetByID(orderID)
	if err != nil || order.UserID != childID {
		return ErrOrderNotFound
	}
	if !order.BoughtForSomeoneElse() || order.BuyerID != parentID {
		return apperr.ForbiddenCode("ERR_NOT_ORDER_PURCHASER", "Bạn chỉ huỷ được đơn do chính bạn mua cho con.")
	}
	return s.cancelLoadedOrder(ctx, order, orderID, reason)
}

// enrolledError: 409 ERR_ALREADY_ENROLLED kèm course_id (và course_title khi biết), đồng thời errors.Is(err,
// ErrAlreadyEnrolled). Câu thông báo theo người đặt và nêu tên khoá để người dùng biết phải bỏ khoá nào khỏi giỏ:
// phụ huynh mua cho con thấy "Con đã học...", học viên tự mua thấy "Bạn đã học...".
func enrolledError(courseID uuid.UUID, courseTitle string, forChild bool) error {
	subject := "Bạn"
	if forChild {
		subject = "Con"
	}
	msg := subject + " đã học khoá học này rồi."
	if courseTitle != "" {
		msg = fmt.Sprintf("%s đã học khoá học \"%s\" rồi.", subject, courseTitle)
	}
	known := apperr.ConflictCode(ChildAlreadyEnrolledCode, msg)
	known.Fields = map[string]any{"course_id": courseID}
	if courseTitle != "" {
		known.Fields["course_title"] = courseTitle
	}
	return fmt.Errorf("%w%w", known, ErrAlreadyEnrolled)
}

func childOrderOpenError(orderID uuid.UUID) error {
	known := apperr.ConflictCode(ChildOrderOpenCode,
		"Con đang có đơn chưa thanh toán cho khoá học này. Bạn có thể thanh toán đơn đó ở tab Học phí của con.")
	known.Fields = map[string]any{"order_id": orderID}
	return known
}

// CreateOrderForChild tạo đơn mua ngay cho con, người trả là phụ huynh. Gọi SAU khi đã kiểm liên kết và quyền thanh
// toán (ParentTuitionService.CreateChildOrder). Idempotency-key được tách không gian theo phụ huynh để không đụng key
// con tự gửi cho đơn của mình.
func (s *OrderService) CreateOrderForChild(ctx context.Context, parentID, childID uuid.UUID, req dto.CreateOrderRequest,
	clashes scheduleClashFinder) (*dto.OrderResponse, error) {
	req.Source = "buy_now"
	if req.IdempotencyKey != "" {
		req.IdempotencyKey = "parent:" + parentID.String() + ":" + req.IdempotencyKey
	}
	return s.createOrder(ctx, childID, req, createOrderOptions{buyerID: parentID, forChild: true, clashes: clashes})
}

// rejectEnrolledCourses: người học đã có ghi danh còn hiệu lực (chưa xoá, chưa hết hạn) ở một trong các khoá. Áp dụng
// cho MỌI đơn (phụ huynh mua cho con lẫn học viên tự mua qua buy_now/giỏ/"Tạo đơn mới"): trước đây chỉ nhánh phụ huynh
// gọi, học viên tạo được đơn cho khoá đã học, trả tiền rồi fulfillment bỏ qua khoá đó mà đơn vẫn completed.
func rejectEnrolledCourses(db *gorm.DB, userID uuid.UUID, courseIDs []uuid.UUID, forChild bool) error {
	var enrolled []uuid.UUID
	err := db.Model(&model.Enrollment{}).
		Where("user_id = ? AND course_id IN ? AND (expires_at IS NULL OR expires_at > ?)", userID, courseIDs, time.Now()).
		Order("course_id").Limit(1).Pluck("course_id", &enrolled).Error
	if err != nil {
		return fmt.Errorf("check enrollment: %w", err)
	}
	if len(enrolled) > 0 {
		var titles []string
		// Không có tên (khoá bị xoá mềm...) thì vẫn chặn, chỉ thiếu tên trong câu thông báo.
		_ = db.Model(&model.Course{}).Where("id = ?", enrolled[0]).Limit(1).Pluck("title", &titles).Error
		title := ""
		if len(titles) > 0 {
			title = titles[0]
		}
		return enrolledError(enrolled[0], title, forChild)
	}
	return nil
}

// rejectChildOpenOrders chạy TRONG transaction tạo đơn, sau khoá advisory theo người học (cùng khoá con dùng khi tự
// tạo đơn), nên phụ huynh và con không cùng lúc tạo hai đơn cho một khoá. Đơn đã cấp mã đang đối chiếu dùng đúng lỗi
// ERR_PAYMENT_VERIFYING như khi con tự mua; đơn mở còn lại trả ERR_CHILD_ORDER_OPEN.
func rejectChildOpenOrders(txDB *gorm.DB, userID uuid.UUID, courseIDs []uuid.UUID) error {
	if err := rejectEnrolledCourses(txDB, userID, courseIDs, true); err != nil {
		return err
	}
	now := time.Now()
	if held, err := paymentVerificationHold(txDB, userID, courseIDs, now); err != nil {
		return err
	} else if held != nil {
		return held
	}
	var open []model.Order
	err := openOrdersOf(txDB, userID, now).
		Where("EXISTS (SELECT 1 FROM order_items oi WHERE oi.order_id = orders.id AND oi.course_id IN ?)", courseIDs).
		Order("created_at").Limit(1).Find(&open).Error
	if err != nil {
		return fmt.Errorf("check child open orders: %w", err)
	}
	if len(open) > 0 {
		return childOrderOpenError(open[0].ID)
	}
	return nil
}

// openOrdersOf: đơn còn mở của người học (cùng điều kiện findReusableOpenOrder: chờ thanh toán còn hạn, hoặc đã có giao
// dịch đang đối chiếu).
func openOrdersOf(txDB *gorm.DB, userID uuid.UUID, now time.Time) *gorm.DB {
	return txDB.Model(&model.Order{}).
		Where("orders.user_id = ? AND orders.status IN ('pending','processing')", userID).
		Where("(orders.status = 'processing' AND orders.payment_transaction_id IS NOT NULL AND orders.payment_transaction_id <> '') OR (orders.payment_code_expired_at IS NOT NULL AND orders.payment_code_expired_at >= ?) OR (orders.payment_code_expired_at IS NULL AND orders.created_at >= ?)",
			now, now.Add(-pendingOrderDefaultTTL))
}

// rejectChildScheduleClashes: mỗi lớp chọn trong đơn không trùng giờ với lớp con đang học, lớp đã chọn ở đơn mở khác của
// con (chưa trả nhưng sẽ xếp lớp khi trả), và lớp chọn trước nó trong cùng đơn. Chạy trong transaction tạo đơn.
func rejectChildScheduleClashes(ctx context.Context, txDB *gorm.DB, childID uuid.UUID, courseIDs []uuid.UUID,
	picks map[uuid.UUID]*model.Class, clashes scheduleClashFinder) error {
	if clashes == nil || len(picks) == 0 {
		return nil
	}
	var also []uuid.UUID
	err := openOrdersOf(txDB, childID, time.Now()).
		Joins("JOIN order_items oi ON oi.order_id = orders.id AND oi.class_id IS NOT NULL").
		Distinct().Pluck("oi.class_id", &also).Error
	if err != nil {
		return fmt.Errorf("child open order classes: %w", err)
	}
	for _, courseID := range courseIDs {
		class := picks[courseID]
		if class == nil {
			continue
		}
		clash, err := clashes.FindClash(ctx, txDB, childID, class.ID, also)
		if err != nil {
			return err
		}
		if clash != nil {
			return scheduleConflictError(courseID, class.ID, clash)
		}
		also = append(also, class.ID)
	}
	return nil
}
