package dto

// Học phí phụ huynh (Discord #8): phụ huynh trả hộ đơn con đã tạo. Các DTO dưới đây bọc đúng DTO của /orders để web
// dùng chung cách hiển thị, chỉ thêm payment_state — trạng thái thanh toán rút gọn cho phụ huynh.

// Giá trị của payment_state.
const (
	PaymentStatePending = "pending" // chưa thanh toán / đang chờ chuyển khoản
	PaymentStateFailed  = "failed"  // đơn huỷ, hết hạn, thất bại
	PaymentStateSuccess = "success" // đã thanh toán (kể cả đơn đã hoàn tiền sau đó: xem status)
	PaymentStateUnknown = "unknown" // chưa đối soát được với ngân hàng
)

// ParentChildOrderDTO — một đơn của con, góc nhìn phụ huynh.
type ParentChildOrderDTO struct {
	OrderResponse
	PaymentState string `json:"payment_state"`
}

// ParentChildOrderListDTO — cùng envelope phân trang với OrderListResponse.
type ParentChildOrderListDTO struct {
	Orders     []ParentChildOrderDTO `json:"orders"`
	TotalCount int64                 `json:"total_count"`
	Page       int                   `json:"page"`
	Limit      int                   `json:"limit"`
	TotalPages int                   `json:"total_pages"`
}

// ParentPaymentStatusDTO — PaymentStatusResponse kèm payment_state.
type ParentPaymentStatusDTO struct {
	PaymentStatusResponse
	PaymentState string `json:"payment_state"`
}

// ParentChildOrderRequest — POST /parent/children/:id/orders: phụ huynh mua ngay cho con (không qua giỏ).
// Khoá theo lớp BẮT BUỘC có lựa chọn lớp trong class_selections (phụ huynh chọn lớp cho con). coupon_code là voucher
// của con (giới hạn mỗi người, "đơn đầu tiên"... xét trên con). Idempotency-Key ở header.
type ParentChildOrderRequest struct {
	CourseIDs       []string            `json:"course_ids" validate:"required,min=1,max=10,dive,uuid"`
	ClassSelections []ClassSelectionDTO `json:"class_selections,omitempty" validate:"omitempty,dive"`
	CouponCode      string              `json:"coupon_code,omitempty"`
	Note            string              `json:"note,omitempty"`
}
