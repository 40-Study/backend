package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"strings"
	"syscall"
	"time"

	"github.com/twitchtv/twirp"
	"study.com/v1/internal/config"
)

// ErrLivekitRequestFailed: LiveKit trả lỗi không phải do mất kết nối (sai khoá/secret, request không hợp lệ, request bị
// huỷ, ...). Handler trả 502 ERR_LIVE_ROOM_FAILED reason LIVEKIT_REQUEST_FAILED, không nói là "không gọi được".
var ErrLivekitRequestFailed = errors.New("livekit request failed")

// ErrLivekitAuthFailed: LiveKit trả lời nhưng từ chối khoá/secret (twirp unauthenticated/permission_denied, HTTP 401/403).
// Bọc ErrLivekitRequestFailed nên vẫn là 502 ERR_LIVE_ROOM_FAILED, chỉ khác reason (LIVEKIT_AUTH_FAILED) để người vận
// hành biết cần kiểm LIVEKIT_API_KEY/LIVEKIT_API_SECRET thay vì địa chỉ.
var ErrLivekitAuthFailed = fmt.Errorf("livekit rejected credentials: %w", ErrLivekitRequestFailed)

// Lý do (trường "reason" của body lỗi) ứng với từng loại lỗi LiveKit.
const (
	LivekitReasonNotConfigured = "LIVEKIT_NOT_CONFIGURED"
	LivekitReasonUnreachable   = "LIVEKIT_UNREACHABLE"
	LivekitReasonAuthFailed    = "LIVEKIT_AUTH_FAILED"
	LivekitReasonRequestFailed = "LIVEKIT_REQUEST_FAILED"
)

// LivekitFailureReason trả reason của một lỗi đã phân loại (xem classifyLivekitError), "" nếu không phải lỗi LiveKit.
func LivekitFailureReason(err error) string {
	switch {
	case errors.Is(err, ErrLivekitNotConfigured):
		return LivekitReasonNotConfigured
	case errors.Is(err, ErrLivekitUnavailable):
		return LivekitReasonUnreachable
	case errors.Is(err, ErrLivekitAuthFailed):
		return LivekitReasonAuthFailed
	case errors.Is(err, ErrLivekitRequestFailed):
		return LivekitReasonRequestFailed
	}
	return ""
}

// LivekitCallError: lỗi của một lệnh quản trị LiveKit (ngoài CreateRoom) đã phân loại. errors.Is đi tới Kind (sentinel ở
// trên) để handler chọn status/reason, và tới lỗi gốc của SDK. Error() không chứa lỗi gốc để không lộ ra client.
type LivekitCallError struct {
	Op   string
	Kind error
	Err  error
}

func (e *LivekitCallError) Error() string   { return "livekit " + e.Op + ": " + e.Kind.Error() }
func (e *LivekitCallError) Unwrap() []error { return []error{e.Kind, e.Err} }

// isLivekitAuthRejected: LiveKit (hoặc proxy trước nó) từ chối thông tin xác thực. Client twirp đổi HTTP 401/403 không
// đúng định dạng twirp thành mã unauthenticated/permission_denied nên một nhánh là đủ.
func isLivekitAuthRejected(err error) bool {
	var te twirp.Error
	if !errors.As(err, &te) {
		return false
	}
	return te.Code() == twirp.Unauthenticated || te.Code() == twirp.PermissionDenied
}

// isLivekitNotFound: LiveKit trả lời là không tìm thấy đối tượng (twirp not_found, HTTP 404), ví dụ người tham gia không
// còn kết nối hoặc phòng đã đóng.
func isLivekitNotFound(err error) bool {
	var te twirp.Error
	return errors.As(err, &te) && te.Code() == twirp.NotFound
}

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

// classifyLivekitError chuyển lỗi của một lệnh quản trị LiveKit thành sentinel để handler chọn đúng status: thiếu cấu
// hình giữ nguyên, lỗi mạng -> ErrLivekitUnavailable, sai khoá/secret -> ErrLivekitAuthFailed, còn lại ->
// ErrLivekitRequestFailed.
func classifyLivekitError(err error) error {
	switch {
	case errors.Is(err, ErrLivekitNotConfigured):
		return ErrLivekitNotConfigured
	case isLivekitUnreachable(err):
		return ErrLivekitUnavailable
	case isLivekitAuthRejected(err):
		return ErrLivekitAuthFailed
	default:
		return ErrLivekitRequestFailed
	}
}

// classifyCreateRoomError: phân loại lỗi CreateRoom (giữ tên cũ cho các chỗ gọi sẵn có).
func classifyCreateRoomError(err error) error { return classifyLivekitError(err) }

// livekitCallFailure phân loại lỗi của lệnh quản trị LiveKit op trên phòng roomName, ghi log lỗi gốc kèm ngữ cảnh ở phía
// server và trả *LivekitCallError cho handler. err nil thì trả nil.
func livekitCallFailure(cfg *config.Config, op, roomName string, err error) error {
	if err == nil {
		return nil
	}
	kind := classifyLivekitError(err)
	log.Printf("[LIVEKIT] %s (phòng %s) thất bại, %s, LiveKit tại %s (LIVEKIT_NODE_IP:LIVEKIT_NODE_PORT): %v",
		op, roomName, LivekitFailureReason(kind), livekitAdminAddr(cfg), err)
	return &LivekitCallError{Op: op, Kind: kind, Err: err}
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
	case ErrLivekitAuthFailed:
		log.Printf("[LIVEKIT] mở phòng %s thất bại: LiveKit tại %s từ chối khoá/secret (kiểm LIVEKIT_API_KEY/LIVEKIT_API_SECRET): %v", roomName, livekitAdminAddr(cfg), err)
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
			"thì LIVEKIT_NODE_IP nên là 127.0.0.1 (localhost), không phải host.docker.internal.", addr, err)
		return false
	}
	_ = conn.Close()
	return true
}
