package service

import (
	"time"

	"study.com/v1/internal/dto"
)

// orderPaymentState: trạng thái thanh toán rút gọn cho phụ huynh, từ dữ liệu ĐÃ LƯU của đơn (danh sách/chi tiết, không
// tra ngân hàng). Đơn processing có mã đã quá hạn (ExpiresAt = payment_code_expired_at) đang ở ân hạn đối soát
// (paymentReconcileGracePeriod): tiền có thể đã về mà chưa khớp, nên là "unknown" chứ chưa phải pending hay failed.
func orderPaymentState(o *dto.OrderResponse, now time.Time) string {
	switch o.Status {
	case "completed", "refunded":
		return dto.PaymentStateSuccess
	case "pending":
		return dto.PaymentStatePending
	case "processing":
		if o.ExpiresAt != nil && now.After(*o.ExpiresAt) {
			return dto.PaymentStateUnknown
		}
		return dto.PaymentStatePending
	default: // failed, cancelled, expired
		return dto.PaymentStateFailed
	}
}

// statusPaymentState: như orderPaymentState nhưng từ kết quả kiểm tra thanh toán (đã tra ngân hàng). Reconciling /
// BankUnavailable = chưa đối soát được, ưu tiên hơn trạng thái đơn vì đơn vẫn có thể đổi khi đối soát xong.
func statusPaymentState(st *dto.PaymentStatusResponse) string {
	switch {
	case st.Status == "completed" || st.Status == "refunded":
		return dto.PaymentStateSuccess
	case st.Reconciling || st.BankUnavailable:
		return dto.PaymentStateUnknown
	case st.Status == "pending" || st.Status == "processing":
		return dto.PaymentStatePending
	default:
		return dto.PaymentStateFailed
	}
}
