package app

import (
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
)

// wirePaymentCompletion nối kênh báo thanh toán hoàn tất (socket payment_status + thông báo in-app) cho đơn hàng và
// lượt mua xu, và cho job đối chiếu đơn hàng quét cả lượt mua xu đang chờ.
func wirePaymentCompletion(s *Services, notifier *socket.Notifier) {
	completion := service.NewPaymentCompletionNotifier(nil, s.Notification)
	if notifier != nil { // không gán *socket.Notifier nil vào interface (typed nil sẽ panic khi gửi)
		completion = service.NewPaymentCompletionNotifier(notifier, s.Notification)
	}
	s.PaymentCompletion = completion
	s.Payment.SetCompletionNotifier(completion)
	s.Order.SetCompletionNotifier(completion) // đơn 0đ phụ huynh mua cho con
	s.Coin.SetCompletionNotifier(completion)
	s.Payment.SetCoinSweep(s.Coin.ReconcilePendingPurchases)
}
