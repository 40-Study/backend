package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ===== Order DTOs =====

// M-01 (audit 260909 vòng 2): thêm validate tag cho Source (bắt buộc, chỉ 2 giá trị hợp lệ)
// và CourseIDs (mỗi phần tử phải là UUID hợp lệ khi source=buy_now) — trước đây không có
// tag nào nên ValidateStruct (nếu handler có gọi) cũng không kiểm tra được gì trên DTO này.
type CreateOrderRequest struct {
	Source         string   `json:"source" validate:"required,oneof=cart buy_now"` // "cart" or "buy_now"
	CourseIDs      []string `json:"course_ids,omitempty" validate:"omitempty,dive,uuid"`
	CouponCode     string   `json:"coupon_code,omitempty"`
	Note           string   `json:"note,omitempty"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
	// ClassSelections (tuỳ chọn): lớp chọn cho từng khoá. source=cart: ghi đè class_id của mục giỏ; buy_now: nguồn duy nhất.
	// Mục thuộc khoá không có trong đơn bị bỏ qua.
	ClassSelections []ClassSelectionDTO `json:"class_selections,omitempty" validate:"omitempty,dive"`
}

// ClassSelectionDTO: một lựa chọn lớp cho một khoá khi tạo đơn.
type ClassSelectionDTO struct {
	CourseID uuid.UUID `json:"course_id" validate:"required"`
	ClassID  uuid.UUID `json:"class_id" validate:"required"`
}

// EnrollCourseRequestDTO: body tuỳ chọn của POST /courses/:courseId/enroll (body rỗng vẫn hợp lệ).
type EnrollCourseRequestDTO struct {
	ClassID *uuid.UUID `json:"class_id"`
}

type OrderResponse struct {
	ID             uuid.UUID           `json:"id"`
	OrderNumber    string              `json:"order_number"`
	Subtotal       decimal.Decimal     `json:"subtotal"`
	DiscountAmount decimal.Decimal     `json:"discount_amount"`
	TaxAmount      decimal.Decimal     `json:"tax_amount"`
	TotalAmount    decimal.Decimal     `json:"total_amount"`
	Currency       string              `json:"currency"` // e.g., "VND"
	Status         string              `json:"status"`
	PaymentMethod  *string             `json:"payment_method,omitempty"`
	PaymentGateway *string             `json:"payment_gateway,omitempty"`
	PaidAt         *time.Time          `json:"paid_at,omitempty"`
	CouponID       *uuid.UUID          `json:"coupon_id,omitempty"`
	Notes          *string             `json:"notes,omitempty"`
	Items          []OrderItemResponse `json:"items"`
	CreatedAt      time.Time           `json:"created_at"`
	ExpiresAt      *time.Time          `json:"expires_at,omitempty"`
	// PaymentCodeIssued (review #76 vòng 4): đơn chưa hoàn tất đã từng được cấp mã chuyển khoản, nên
	// có thể đã có tiền về. Web hiện "Kiểm tra thanh toán" cho đơn đã huỷ/hết hạn có cờ này.
	PaymentCodeIssued bool `json:"payment_code_issued,omitempty"`
	// RefundNeeded (review #76 final, quyết định 1): đơn đã đóng nhận được tiền (không khôi phục) —
	// cần hoàn tiền thủ công. Nguồn: history payment_after_expiry.
	RefundNeeded bool `json:"refund_needed,omitempty"`
	// LateRefundedAt: admin đã xác nhận hoàn tiền xong cho khoản tiền về muộn (refund_needed khi đó
	// = false). Web đổi badge "Cần hoàn tiền" thành "Đã hoàn tiền".
	LateRefundedAt *time.Time `json:"late_refunded_at,omitempty"`
	// LateRefunds (L6 mục 3): từng khoản tiền về muộn — chỉ admin nhận được (hideInternalRefundFields
	// bỏ khỏi bản của học viên). refund_needed / late_refunded_at giữ nguyên nghĩa.
	LateRefunds *LateRefundSummary `json:"late_refunds,omitempty"`
	// Refund* (B6, QA vòng 2): chỉ có khi đơn đã hoàn tiền — trang chi tiết admin hiển thị dấu vết
	// đối soát (lý do, mã giao dịch chuyển khoản, thời điểm).
	RefundReason         *string    `json:"refund_reason,omitempty"`
	RefundTransactionRef *string    `json:"refund_transaction_ref,omitempty"`
	RefundedAt           *time.Time `json:"refunded_at,omitempty"`
	// Buyer (QA4-A08, contract 5): người mua, chỉ có ở GET /orders/:id (admin xem đơn bất kỳ; chủ đơn thấy
	// chính mình). Danh sách đơn không có trường này.
	Buyer *OrderBuyer `json:"buyer,omitempty"`
	// LƯU Ý: `buyer` (ở trên, giữ tên cũ) là CHỦ ĐƠN = người học. Người đặt đơn khi khác người học (phụ huynh mua cho
	// con) là `purchaser_id` / `purchased_by`. PurchaserID = orders.buyer_id (bằng chủ đơn khi tự mua); BeneficiaryUserID =
	// người được ghi danh (= chủ đơn). PurchasedByParent: người đặt khác người học. PurchasedBy: người đặt, chỉ ở chi tiết.
	PurchaserID       uuid.UUID   `json:"purchaser_id"`
	BeneficiaryUserID uuid.UUID   `json:"beneficiary_user_id"`
	PurchasedByParent bool        `json:"purchased_by_parent,omitempty"`
	PurchasedBy       *OrderBuyer `json:"purchased_by,omitempty"`
}

// OrderBuyer — người mua của một đơn (QA4-A08).
type OrderBuyer struct {
	ID       uuid.UUID `json:"id"`
	FullName string    `json:"full_name"`
	Email    string    `json:"email"`
}

type OrderItemResponse struct {
	ID             uuid.UUID       `json:"id"`
	CourseID       uuid.UUID       `json:"course_id"`
	CourseName     string          `json:"course_name"`
	Price          decimal.Decimal `json:"price"`
	DiscountAmount decimal.Decimal `json:"discount_amount"`
	FinalPrice     decimal.Decimal `json:"final_price"`
	// ClassID/ClassName: lớp đã chọn lúc mua; luôn có mặt, null khi không chọn. Ở GET /orders/:id của đơn đã hoàn tất, khi học viên đã
	// có lớp thì đây là lớp họ ĐANG Ở (có thể khác lớp đã chọn, xem ClassPlacement).
	ClassID   *uuid.UUID `json:"class_id"`
	ClassName *string    `json:"class_name"`
	// ClassPlacement (chỉ GET /orders/:id của đơn đã hoàn tất, ngoài ra null): "assigned" đã vào lớp đã chọn, "reassigned" lớp đã chọn
	// không nhận được nên được xếp sang lớp khác của khoá, "pending" chưa có lớp (chờ giáo viên xếp). Null với khoá tự học.
	ClassPlacement *string `json:"class_placement"`
	// FirstSessionAt: buổi học sắp tới gần nhất của lớp đang ở (RFC3339, giờ VN); null khi chưa có lớp hoặc lớp chưa có lịch.
	FirstSessionAt *time.Time `json:"first_session_at"`
}

type OrderListResponse struct {
	Orders     []OrderResponse `json:"orders"`
	TotalCount int64           `json:"total_count"`
	Page       int             `json:"page"`
	Limit      int             `json:"limit"`
	TotalPages int             `json:"total_pages"`
}

type CancelOrderRequest struct {
	Reason string `json:"reason"`
}

// ===== Payment DTOs =====

type CreatePaymentIntentRequest struct {
	PaymentMethod  string `json:"payment_method" validate:"required,oneof=qr_transfer bank_transfer"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type PaymentIntentResponse struct {
	OrderID          uuid.UUID         `json:"order_id"`
	PaymentCode      string            `json:"payment_code"`
	QRContent        string            `json:"qr_content,omitempty"`
	BankTransferInfo *BankTransferInfo `json:"bank_transfer_info,omitempty"`
	Amount           decimal.Decimal   `json:"amount"`
	Currency         string            `json:"currency"`
	ExpiredAt        time.Time         `json:"expired_at"`
}

type BankTransferInfo struct {
	BankName      string `json:"bank_name"`
	AccountNumber string `json:"account_number"`
	AccountName   string `json:"account_name"`
	Content       string `json:"content"`
}

type PaymentStatusResponse struct {
	OrderID uuid.UUID       `json:"order_id"`
	Status  string          `json:"status"`
	PaidAt  *time.Time      `json:"paid_at,omitempty"`
	Amount  decimal.Decimal `json:"amount"`
	// LatePaymentReceived (re-review #76 vòng 2): đơn "expired" nhưng hệ thống đã nhận tiền cho mã
	// này sau hạn (hoặc sai số tiền). Web báo "bộ phận hỗ trợ sẽ hoàn tiền", không mời trả lại.
	LatePaymentReceived bool `json:"late_payment_received,omitempty"`
	// Reconciling (review #76 vòng 3): đơn có mã chuyển khoản chưa đối chiếu xong với ngân hàng
	// (đang trong ân hạn 30 phút sau hạn mã, hoặc ngân hàng lỗi/timeout). Không phải kết quả cuối.
	Reconciling bool `json:"reconciling,omitempty"`
	// BankUnavailable (review #76 final): lần kiểm này KHÔNG tra được ngân hàng (lỗi, timeout, service
	// chưa chạy). Web phân biệt "ngân hàng lỗi, thử lại sau" với "chưa có giao dịch".
	BankUnavailable bool `json:"bank_unavailable,omitempty"`
}

type PaymentWebhookRequest struct {
	Provider      string `json:"provider"`
	EventID       string `json:"event_id"`
	TransactionID string `json:"transaction_id"`
	Amount        string `json:"amount"`
	Currency      string `json:"currency"`
	OrderNumber   string `json:"order_number"`
	Status        string `json:"status"`
	Signature     string `json:"signature"`
	Timestamp     int64  `json:"timestamp"`
	RawPayload    string `json:"-"`
	Headers       string `json:"-"`
}

// ===== Cart DTOs =====

type AddCartItemRequest struct {
	CourseID string `json:"course_id"`
}

type CartItemResponse struct {
	ID         uuid.UUID       `json:"id"`
	CourseID   uuid.UUID       `json:"course_id"`
	CourseName string          `json:"course_name"`
	Price      decimal.Decimal `json:"price"`
	CreatedAt  time.Time       `json:"created_at"`
}

type CartListResponse struct {
	Items    []CartItemResponse `json:"items"`
	Subtotal decimal.Decimal    `json:"subtotal"`
}

// ===== Coupon DTOs =====

type ValidateCouponRequest struct {
	CouponCode string          `json:"coupon_code"`
	CourseIDs  []string        `json:"course_ids"`
	Subtotal   decimal.Decimal `json:"subtotal"`
}

type ValidateCouponResponse struct {
	Valid          bool             `json:"valid"`
	CouponCode     string           `json:"coupon_code,omitempty"`
	DiscountType   string           `json:"discount_type,omitempty"`
	DiscountValue  decimal.Decimal  `json:"discount_value,omitempty"`
	MinPurchase    *decimal.Decimal `json:"min_purchase,omitempty"`
	MaxDiscount    *decimal.Decimal `json:"max_discount,omitempty"`
	DiscountAmount decimal.Decimal  `json:"discount_amount"`
	Message        string           `json:"message,omitempty"`
}

// ===== Admin Orders / Refund / Revenue Report =====
// Tính năng đơn hàng+hoàn tiền+doanh thu nền tảng (quyết định chủ dự án 27/09/2026).

// AdminOrderItemBrief — 1 dòng khoá học trong đơn, hiển thị ở danh sách admin.
type AdminOrderItemBrief struct {
	CourseID    uuid.UUID       `json:"course_id"`
	CourseTitle string          `json:"course_title"`
	FinalPrice  decimal.Decimal `json:"final_price"`
}

// AdminOrderListItem — 1 dòng đơn hàng trong GET /orders/admin.
type AdminOrderListItem struct {
	ID            uuid.UUID             `json:"id"`
	OrderNumber   string                `json:"order_number"`
	UserID        uuid.UUID             `json:"user_id"`
	UserEmail     string                `json:"user_email"`
	TotalAmount   decimal.Decimal       `json:"total_amount"`
	Currency      string                `json:"currency"`
	Status        string                `json:"status"`
	PaymentMethod *string               `json:"payment_method,omitempty"`
	CreatedAt     time.Time             `json:"created_at"`
	PaidAt        *time.Time            `json:"paid_at,omitempty"`
	Items         []AdminOrderItemBrief `json:"items"`
	// RefundNeeded (review #76 final): đơn đã đóng nhận được tiền, admin cần hoàn tiền thủ công.
	RefundNeeded bool `json:"refund_needed,omitempty"`
	// LateRefundedAt: xem OrderResponse.LateRefundedAt.
	LateRefundedAt *time.Time `json:"late_refunded_at,omitempty"`
	// LateRefunds (L6 mục 3): từng khoản tiền về muộn của đơn (số khoản chờ hoàn, tổng tiền, mã giao
	// dịch). nil khi đơn chưa từng nhận tiền về muộn. refund_needed / late_refunded_at giữ nguyên nghĩa.
	LateRefunds *LateRefundSummary `json:"late_refunds,omitempty"`
	// Đơn phụ huynh mua cho con (người đặt khác chủ đơn): người đặt, để admin xử lý hoàn tiền biết ai đã đặt/trả.
	PurchasedByParent bool       `json:"purchased_by_parent,omitempty"`
	PurchaserID       *uuid.UUID `json:"purchaser_id,omitempty"`
	PurchaserEmail    string     `json:"purchaser_email,omitempty"`
}

// LateRefundSummary — các khoản tiền về muộn của một đơn, cho trang admin đơn hàng.
type LateRefundSummary struct {
	PendingCount  int              `json:"pending_count"`
	PendingAmount decimal.Decimal  `json:"pending_amount"`
	Items         []LateRefundItem `json:"items"`
}

// LateRefundItem — một khoản tiền về muộn (một giao dịch ngân hàng). Ref là khoá để gửi lại ở
// LateRefundRequest.Refs: bằng TransactionID, hoặc "history:<id>" khi dòng cũ không có mã giao dịch.
type LateRefundItem struct {
	Ref           string     `json:"ref"`
	TransactionID string     `json:"transaction_id"`
	Amount        string     `json:"amount"`
	FlaggedAt     time.Time  `json:"flagged_at"`
	Refunded      bool       `json:"refunded"`
	RefundedAt    *time.Time `json:"refunded_at,omitempty"`
}

// AdminOrderListResponse — envelope phân trang (mẫu OrderListResponse chuẩn mới của 4 phase).
type AdminOrderListResponse struct {
	Items      []AdminOrderListItem `json:"items"`
	TotalCount int64                `json:"total_count"`
	Page       int                  `json:"page"`
	Limit      int                  `json:"limit"`
	TotalPages int                  `json:"total_pages"`
}

// RefundOrderRequest — POST /orders/admin/:id/refund.
//
// RefundMethod (quyết định chủ dự án #1, 27/09/2026): hoàn tiền = admin xác nhận ĐÃ chuyển
// khoản thủ công NGOÀI hệ thống — "KHÔNG hoàn vào ví xu". Enum chỉ còn ĐÚNG 1 giá trị hợp lệ
// (khác bản phác thảo ban đầu ở phase-02-orders-refund.md, vốn để "wallet_credit" là placeholder
// TRƯỚC KHI có quyết định) — giữ field (thay vì xoá hẳn) để không phải đổi contract lần nữa nếu
// sau này có quyết định khác, nhưng validate CHẶN wallet_credit ngay ở tầng request.
type RefundOrderRequest struct {
	Reason       string `json:"reason" validate:"required,max=500"`
	RefundMethod string `json:"refund_method" validate:"required,oneof=manual_bank_transfer"`
	// TransactionRef (B6, quyết định #1 "kèm ghi chú/mã giao dịch"): mã giao dịch chuyển khoản
	// hoàn tiền admin đã làm ngoài hệ thống, bắt buộc để đối soát sao kê ngân hàng.
	TransactionRef string `json:"transaction_ref" validate:"required,max=100"`
}

// RefundOrderResponse — 200 của POST /orders/admin/:id/refund.
type RefundOrderResponse struct {
	ID         uuid.UUID `json:"id"`
	Status     string    `json:"status"`
	RefundedAt time.Time `json:"refunded_at"`
}

// LateRefundRequest — POST /orders/admin/:id/late-refund: admin xác nhận ĐÃ chuyển khoản hoàn lại
// khoản tiền về muộn cho đơn đã đóng. Cả hai trường đều tuỳ chọn (ghi chú / mã giao dịch hoàn).
type LateRefundRequest struct {
	Note           string `json:"note" validate:"omitempty,max=500"`
	TransactionRef string `json:"transaction_ref" validate:"omitempty,max=100"`
	// Refs (L6 mục 3): các khoản (LateRefundItem.Ref) vừa hoàn. Bỏ trống = hoàn mọi khoản đang chờ
	// (hành vi cũ). Chỉ các khoản được nêu bị tắt cờ; khoản khác vẫn cần hoàn.
	Refs []string `json:"refs" validate:"omitempty,max=100,dive,max=255"`
}

// LateRefundResponse — 200 của POST /orders/admin/:id/late-refund. AlreadyRecorded = true khi đơn
// đã được ghi nhận hoàn từ trước (gọi lại không tạo thêm dòng history).
type LateRefundResponse struct {
	ID              uuid.UUID `json:"id"`
	RefundNeeded    bool      `json:"refund_needed"`
	LateRefundedAt  time.Time `json:"late_refunded_at"`
	AlreadyRecorded bool      `json:"already_recorded"`
	// RefundedRefs: các khoản vừa được ghi hoàn trong lần gọi này (rỗng khi already_recorded).
	// PendingCount: số khoản còn chờ hoàn sau lần gọi (refund_needed = PendingCount > 0).
	RefundedRefs []string `json:"refunded_refs,omitempty"`
	PendingCount int      `json:"pending_count"`
}

// RevenueReportResponse — GET /admin/reports/revenue.
//
// PlatformFeeAmount/TeacherShareAmount (LỆCH so với ví dụ JSON gốc ở phase-02-orders-refund.md —
// xem ghi chú "Deviation" đầu file đó): quyết định chủ dự án #2 yêu cầu báo cáo hiện "gộp / phí
// nền tảng / phần giảng viên" — 2 field này bổ sung, KHÔNG có trong bản phác thảo ban đầu.
//
// Ngữ nghĩa: mọi số liệu tính trên các đơn TẠO trong kỳ (lọc theo orders.created_at). GrossRevenue =
// mọi đơn tạo trong kỳ đã thu tiền (completed + refunded); RefundAmount = phần refunded;
// NetRevenue = Gross − Refund (= phần completed, trước phí nền tảng); PlatformFeeAmount tính trên đơn
// completed; OrgShareAmount = phần sau phí của các item khoá thuộc tổ chức trong đơn completed (vào ví tổ chức);
// TeacherShareAmount = Net − PlatformFeeAmount − OrgShareAmount. Đơn hoàn tiền SAU kỳ tạo đơn làm báo cáo
// của kỳ tạo đơn được tính lại (refund tăng, net giảm); kỳ hoàn tiền không ghi nhận refund đó.
type RevenueReportResponse struct {
	GrossRevenue       decimal.Decimal  `json:"gross_revenue"`
	RefundAmount       decimal.Decimal  `json:"refund_amount"`
	NetRevenue         decimal.Decimal  `json:"net_revenue"`
	PlatformFeeAmount  decimal.Decimal  `json:"platform_fee_amount"`
	TeacherShareAmount decimal.Decimal  `json:"teacher_share_amount"`
	OrgShareAmount     decimal.Decimal  `json:"org_share_amount"`
	TransactionCount   int64            `json:"transaction_count"`
	CompletedCount     int64            `json:"completed_count"`
	RefundedCount      int64            `json:"refunded_count"`
	SuccessRate        float64          `json:"success_rate"`
	Currency           string           `json:"currency"`
	ByStatus           map[string]int64 `json:"by_status"`
}

// PlatformFeeSettingResponse — GET/PUT /admin/settings/platform-fee.
type PlatformFeeSettingResponse struct {
	PlatformFeePercent decimal.Decimal `json:"platform_fee_percent"`
}

// UpdatePlatformFeeRequest — PUT /admin/settings/platform-fee. Không dùng tag "required": 0%
// (giá trị mặc định/hợp lệ) là input HỢP LỆ — validator coi struct decimal.Decimal zero-value là
// "rỗng" nên "required" sẽ từ chối nhầm 0%. Khoảng hợp lệ [0,100] được kiểm ở service layer
// (PlatformSettingService.SetPlatformFeePercent).
type UpdatePlatformFeeRequest struct {
	PlatformFeePercent decimal.Decimal `json:"platform_fee_percent"`
}

// ===== Error Response =====

type ErrorResponse struct {
	Code      string      `json:"code"`
	Message   string      `json:"message"`
	Details   interface{} `json:"details,omitempty"`
	RequestID string      `json:"request_id"`
}
