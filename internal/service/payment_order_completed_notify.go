package service

import (
	"log"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// notifyOrderCompleted báo đơn vừa hoàn tất, dù đơn hoàn tất từ lượt hỏi của web, nút "Tôi đã chuyển khoản" hay job
// nền. Chỉ completePaidOrder gọi, sau commit, đúng một lần mỗi đơn. Người nhận và nội dung: orderCompletionEvents
// (chủ đơn, người đặt đơn nếu khác, phụ huynh đã cấp mã trả hộ; mỗi người đúng một thông báo).
func (s *PaymentService) notifyOrderCompleted(order *model.Order, paidAt time.Time) {
	if s.completionNotifier == nil {
		return
	}
	payer, found, err := parentPayerOf(s.orderHistoryRepo, order.ID, nil)
	if err != nil {
		log.Printf("[PAYMENT-NOTIFY] order=%s đọc phụ huynh trả hộ lỗi: %v", order.ID, err)
	}
	if !found {
		payer = uuid.Nil
	}
	for _, ev := range orderCompletionEvents(s.orderRepo.TxDB(), order, payer, paidAt) {
		s.completionNotifier.Notify(ev)
	}
}
