package service

import (
	"context"
	"errors"
	"net"
	"syscall"
)

// ErrLivekitRequestFailed: LiveKit trả lỗi không phải do mất kết nối (sai khoá/secret, request không hợp lệ, request bị
// huỷ, ...). Handler trả 502 ERR_LIVE_ROOM_FAILED reason LIVEKIT_REQUEST_FAILED, không nói là "không gọi được".
var ErrLivekitRequestFailed = errors.New("livekit request failed")

// isLivekitUnreachable: lỗi tầng mạng khi gọi LiveKit (không phân giải được tên, connection refused, timeout/hết
// deadline). SDK LiveKit (twirp) bọc lỗi HTTP client bằng Unwrap nên errors.As/Is đi tới được *net.OpError.
// Request bị huỷ (context.Canceled) không tính: LiveKit có thể vẫn chạy bình thường.
func isLivekitUnreachable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return true
	}
	var opErr *net.OpError
	var dnsErr *net.DNSError
	if errors.As(err, &opErr) || errors.As(err, &dnsErr) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// classifyCreateRoomError chuyển lỗi CreateRoom thành sentinel để handler chọn đúng status: thiếu cấu hình giữ
// nguyên, lỗi mạng -> ErrLivekitUnavailable, còn lại -> ErrLivekitRequestFailed.
func classifyCreateRoomError(err error) error {
	switch {
	case errors.Is(err, ErrLivekitNotConfigured):
		return ErrLivekitNotConfigured
	case isLivekitUnreachable(err):
		return ErrLivekitUnavailable
	default:
		return ErrLivekitRequestFailed
	}
}
