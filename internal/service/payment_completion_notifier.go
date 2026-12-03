package service

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
)

// Báo người dùng ngay khi một khoản thanh toán chuyển khoản được xác nhận, dù ai làm nó hoàn tất: web hỏi trạng thái,
// nút "Tôi đã chuyển khoản" hay job đối chiếu nền. Trước đây sự kiện socket payment_status có sẵn nhưng không chỗ nào
// gọi, nên người đã đóng hộp thoại QR không biết tiền đã về cho tới khi tự mở lại trang.
//
// Hai kênh cho mỗi người nhận:
//   - payment_status qua WebSocket: hộp thoại đang mở (hoặc trang bất kỳ đang nghe) cập nhật ngay, không chờ lượt poll;
//   - thông báo in-app loại payment_success: còn lại trong chuông thông báo, và được đẩy realtime như mọi thông báo khác.
//
// Gọi đúng MỘT lần cho mỗi lần chuyển sang "hoàn tất" (chỉ request thắng khoá mới gọi), sau khi transaction đã commit.
// Lỗi gửi chỉ được log: thanh toán đã ghi xong, không được đổi kết quả vì thông báo hỏng.

// Loại khoản thanh toán, dùng làm reference_type của sự kiện và của thông báo.
const (
	PaymentKindOrder        = "order"
	PaymentKindCoinPurchase = "coin_purchase"
	// PaymentKindPlatformFeeInvoice — hoá đơn phí sàn theo kỳ (= bank_transaction_usages.reference_type của nó).
	PaymentKindPlatformFeeInvoice = "platform_fee_invoice"
)

// PaymentStatusEvent — payload của sự kiện socket payment_status.
type PaymentStatusEvent struct {
	ReferenceType string `json:"reference_type"`
	ReferenceID   string `json:"reference_id"`
	// OrderID chỉ có với đơn hàng (= ReferenceID), để client lọc theo đơn mà không cần đọc reference_type.
	OrderID string `json:"order_id,omitempty"`
	Status  string `json:"status"`
	Amount  string `json:"amount"`
	PaidAt  string `json:"paid_at,omitempty"`
}

// PaymentCompleted mô tả một khoản vừa hoàn tất.
type PaymentCompleted struct {
	Kind        string
	ReferenceID uuid.UUID
	Amount      decimal.Decimal
	PaidAt      time.Time
	// Recipients: người nhận (chủ đơn, phụ huynh trả hộ...). Trùng hoặc uuid.Nil được bỏ.
	Recipients []uuid.UUID
	// Title/Content của thông báo in-app.
	Title   string
	Content string
	// Data: dữ liệu kèm thông báo in-app (vd child_id để phụ huynh mở đúng trang của con). Rỗng = không có.
	Data json.RawMessage
}

// paymentStatusPusher — phần của socket.Notifier dùng ở đây (test thay bằng bản ghi lại).
type paymentStatusPusher interface {
	SendPaymentStatus(userID uuid.UUID, payload interface{})
}

// paymentNotificationSender — phần của NotificationService dùng ở đây.
type paymentNotificationSender interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

// PaymentCompletionNotifier gửi socket + thông báo in-app khi một khoản thanh toán hoàn tất. nil-safe: notifier nil
// (test, hoặc chưa nối) thì không gửi gì.
type PaymentCompletionNotifier struct {
	socket        paymentStatusPusher
	notifications paymentNotificationSender
}

func NewPaymentCompletionNotifier(socket paymentStatusPusher, notifications paymentNotificationSender) *PaymentCompletionNotifier {
	return &PaymentCompletionNotifier{socket: socket, notifications: notifications}
}

// Notify gửi cho mọi người nhận của ev. Không trả lỗi (xem đầu file).
func (n *PaymentCompletionNotifier) Notify(ev PaymentCompleted) {
	if n == nil {
		return
	}
	recipients := uniqueRecipients(ev.Recipients)
	if len(recipients) == 0 {
		return
	}
	payload := PaymentStatusEvent{
		ReferenceType: ev.Kind,
		ReferenceID:   ev.ReferenceID.String(),
		Status:        "completed",
		Amount:        ev.Amount.String(),
	}
	if ev.Kind == PaymentKindOrder {
		payload.OrderID = payload.ReferenceID
	}
	if !ev.PaidAt.IsZero() {
		payload.PaidAt = ev.PaidAt.UTC().Format(time.RFC3339)
	}
	if n.socket != nil {
		for _, uid := range recipients {
			n.socket.SendPaymentStatus(uid, payload)
		}
	}
	if n.notifications != nil {
		refType := ev.Kind
		refID := ev.ReferenceID
		if err := n.notifications.SendNotification(dto.CreateNotificationDTO{
			Title: ev.Title, Content: ev.Content, NotificationType: "payment_success",
			ReferenceType: &refType, ReferenceID: &refID, UserIDs: recipients, Data: ev.Data,
		}); err != nil {
			log.Printf("[PAYMENT-NOTIFY] %s %s: tạo thông báo lỗi: %v", ev.Kind, ev.ReferenceID, err)
		}
	}
}

func uniqueRecipients(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// formatVND: 1499000 -> "1.499.000đ" cho nội dung thông báo.
func formatVND(amount decimal.Decimal) string {
	digits := amount.Round(0).Abs().StringFixed(0)
	out := make([]byte, 0, len(digits)+len(digits)/3)
	for i := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, '.')
		}
		out = append(out, digits[i])
	}
	sign := ""
	if amount.IsNegative() {
		sign = "-"
	}
	return fmt.Sprintf("%s%sđ", sign, out)
}
