package service

// Bug 04/12/2026: mã chuyển khoản sinh bằng hex chữ thường (PAY...0bbe), khách/app ngân hàng gõ HOA thì bộ đối chiếu
// không khớp và đơn đã trả tiền hết hạn "chưa thanh toán". Mọi mã nội dung chuyển khoản giờ viết HOA toàn bộ.

import (
	"regexp"
	"testing"
)

func TestMaThanhToanVietHoaToanBo(t *testing.T) {
	ps := &PaymentService{}
	cases := []struct {
		name string
		gen  func() string
		re   *regexp.Regexp
	}{
		{"đơn hàng PAY", ps.generatePaymentCode, regexp.MustCompile(`^PAY\d{12}[0-9A-F]{8}$`)},
		{"mua xu COIN", generateCoinPaymentCode, regexp.MustCompile(`^COIN\d{12}[0-9A-F]{8}$`)},
		{"phí sàn PFEE", generatePlatformFeePaymentCode, regexp.MustCompile(`^PFEE\d{12}[0-9A-F]{8}$`)},
	}
	for _, tc := range cases {
		// Lặp nhiều lần: một mã đơn lẻ có thể toàn chữ số, không lộ chữ thường.
		for i := 0; i < 50; i++ {
			if code := tc.gen(); !tc.re.MatchString(code) {
				t.Fatalf("%s: mã %q không viết HOA toàn bộ / sai khuôn", tc.name, code)
			}
		}
	}
}
