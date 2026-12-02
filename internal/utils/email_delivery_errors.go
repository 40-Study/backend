package utils

import (
	"errors"
	"net/textproto"
	"strings"
)

// ErrReservedEmailDomain: địa chỉ thuộc tên miền dành riêng theo RFC 2606 / RFC 6761 (example.*, .test,
// .invalid, .localhost, .example) — không bao giờ có hộp thư thật nên không được liên hệ SMTP.
var ErrReservedEmailDomain = errors.New("email domain is reserved (RFC 2606) and never delivered")

// ErrInvalidEmailAddress: địa chỉ sai định dạng, gửi lại bao nhiêu lần cũng không đổi kết quả.
var ErrInvalidEmailAddress = errors.New("invalid email address")

var reservedEmailDomains = []string{"example.com", "example.net", "example.org"}
var reservedEmailTLDs = []string{"test", "invalid", "localhost", "example"}

// IsReservedEmailDomain báo địa chỉ có thuộc tên miền dành riêng (kể cả tên miền con) hay không.
func IsReservedEmailDomain(email string) bool {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(email[at+1:])), ".")
	for _, d := range reservedEmailDomains {
		if domain == d || strings.HasSuffix(domain, "."+d) {
			return true
		}
	}
	for _, tld := range reservedEmailTLDs {
		if domain == tld || strings.HasSuffix(domain, "."+tld) {
			return true
		}
	}
	return false
}

// IsPermanentEmailError: true khi gửi lại không thể thành công — người nhận không hợp lệ/bị từ chối vĩnh viễn
// (SMTP 5xx) hoặc địa chỉ không bao giờ gửi tới (ErrReservedEmailDomain, ErrInvalidEmailAddress).
// 4xx (tạm thời, vd 454 "Too many login attempts") và lỗi mạng là tạm thời -> được thử lại có backoff.
// Ba loại 5xx KHÔNG phải lỗi của người nhận nên cũng được thử lại có backoff (hết số lần thử thì vẫn bị đánh dấu hỏng):
// 530/534/535 (xác thực/cấu hình SMTP phía ta) và mã nâng cao 5.4.5 (Gmail: hết hạn mức gửi trong ngày, trả 550).
func IsPermanentEmailError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrReservedEmailDomain) || errors.Is(err, ErrInvalidEmailAddress) {
		return true
	}
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		switch tpErr.Code {
		case 530, 534, 535:
			return false
		}
		if strings.Contains(tpErr.Msg, "5.4.5") {
			return false
		}
		return tpErr.Code >= 500 && tpErr.Code < 600
	}
	return false
}
