package service

import (
	"context"
	"errors"
	"log"
	"net"
	"strings"
	"syscall"
	"time"

	"study.com/v1/internal/config"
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

// livekitAdminAddr: địa chỉ backend dùng để gọi API quản trị LiveKit (LIVEKIT_NODE_IP:LIVEKIT_NODE_PORT). Chỉ là host và
// cổng, không chứa khoá/secret, nên ghi log được.
func livekitAdminAddr(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	return net.JoinHostPort(strings.TrimSpace(cfg.LivekitNodeIP), strings.TrimSpace(cfg.LivekitNodePort))
}

// logCreateRoomFailure ghi lỗi gốc của việc mở phòng ở phía server (người dùng chỉ thấy câu tiếng Việt chung). Lỗi gốc
// của SDK chỉ có URL và lỗi mạng, khoá/secret nằm trong header nên không lọt vào đây.
func logCreateRoomFailure(cfg *config.Config, roomName string, kind, err error) {
	switch kind {
	case ErrLivekitNotConfigured:
		log.Printf("[LIVEKIT] mở phòng %s thất bại: LiveKit chưa cấu hình (thiếu LIVEKIT_API_KEY/LIVEKIT_API_SECRET/LIVEKIT_NODE_IP/LIVEKIT_NODE_PORT)", roomName)
	case ErrLivekitUnavailable:
		log.Printf("[LIVEKIT] mở phòng %s thất bại: không kết nối được LiveKit tại %s (LIVEKIT_NODE_IP:LIVEKIT_NODE_PORT): %v", roomName, livekitAdminAddr(cfg), err)
	default:
		log.Printf("[LIVEKIT] mở phòng %s thất bại: LiveKit tại %s từ chối yêu cầu: %v", roomName, livekitAdminAddr(cfg), err)
	}
}

// livekitStartupProbeTimeout: trần thời gian thử kết nối TCP tới LiveKit lúc khởi động.
const livekitStartupProbeTimeout = 3 * time.Second

// warnIfLivekitUnreachable thử mở một kết nối TCP tới địa chỉ quản trị LiveKit (không gửi gì) và chỉ ghi cảnh báo khi
// không tới được, để người vận hành thấy ngay lúc khởi động thay vì đợi giảng viên bấm "Bắt đầu". Không chặn khởi động.
func warnIfLivekitUnreachable(addr string, dial func(network, address string, timeout time.Duration) (net.Conn, error)) bool {
	conn, err := dial("tcp", addr, livekitStartupProbeTimeout)
	if err != nil {
		log.Printf("[LIVEKIT] CẢNH BÁO: không kết nối được LiveKit tại %s (LIVEKIT_NODE_IP:LIVEKIT_NODE_PORT): %v. "+
			"Bắt đầu buổi học trực tuyến sẽ trả 503 LIVEKIT_UNREACHABLE. Backend chạy trực tiếp trên máy (không trong Docker) "+
			"thì LIVEKIT_NODE_IP thường là localhost, không phải host.docker.internal.", addr, err)
		return false
	}
	_ = conn.Close()
	return true
}
