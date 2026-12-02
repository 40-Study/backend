package service

import (
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// notifyOrderCompleted báo đơn vừa hoàn tất cho chủ đơn và phụ huynh đã trả hộ (nếu có), dù đơn hoàn tất từ lượt
// hỏi của web, nút "Tôi đã chuyển khoản" hay job nền. Chỉ completePaidOrder gọi, sau commit, đúng một lần mỗi đơn.
func (s *PaymentService) notifyOrderCompleted(order *model.Order, paidAt time.Time) {
	if s.completionNotifier == nil {
		return
	}
	recipients := []uuid.UUID{order.UserID}
	payer, found, err := parentPayerOf(s.orderHistoryRepo, order.ID, nil)
	if err != nil {
		log.Printf("[PAYMENT-NOTIFY] order=%s đọc phụ huynh trả hộ lỗi: %v", order.ID, err)
	} else if found {
		recipients = append(recipients, payer)
	}
	label := order.OrderNumber
	if label == "" {
		label = order.ID.String()
	}
	s.completionNotifier.Notify(PaymentCompleted{
		Kind:        PaymentKindOrder,
		ReferenceID: order.ID,
		Amount:      order.TotalAmount,
		PaidAt:      paidAt,
		Recipients:  recipients,
		Title:       "Thanh toán thành công",
		Content:     fmt.Sprintf("Đơn hàng %s đã nhận %s. Khoá học đã sẵn sàng trong mục Khoá học của tôi.", label, formatVND(order.TotalAmount)),
	})
}
