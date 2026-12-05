package service

import (
	"context"
	"errors"
	"log"
	"net"
	"strings"
	"syscall"
	"time"

	"study.com/v1/internal/apperr"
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
	case errors.Is(err, ErrLivekitUnavailable):
		return ErrLivekitUnavailable
	case errors.Is(err, ErrLivekitRequestFailed):
		return ErrLivekitRequestFailed
	case isLivekitUnreachable(err):
		return ErrLivekitUnavailable
	default:
		return ErrLivekitRequestFailed
	}
}

// livekitAdminError: lỗi của một lệnh quản trị LiveKit đã được phân loại (kind là ErrLivekitNotConfigured /
// ErrLivekitUnavailable / ErrLivekitRequestFailed). errors.Is thấy kind để handler trả đúng 503/502 kèm reason, còn
// Unwrap giữ nguyên lỗi gốc (twirp, lỗi mạng) cho log và cho isLivekitRoomNotFound.
type livekitAdminError struct {
	kind  error
	cause error
}

func (e *livekitAdminError) Error() string        { return e.kind.Error() + ": " + e.cause.Error() }
func (e *livekitAdminError) Is(target error) bool { return target == e.kind }
func (e *livekitAdminError) Unwrap() error        { return e.cause }

// wrapLivekitAdminError phân loại lỗi của lệnh quản trị `op` (DeleteRoom, UpdateParticipant, ...) và ghi log nêu rõ lệnh nào
// hỏng, tới địa chỉ nào. Trước đây các lệnh này trả lỗi SDK thô (handler gộp thành 500) hoặc bị bỏ qua, nên sai
// LIVEKIT_NODE_IP chỉ lộ ra như "phòng chưa mở" mà không có nguyên nhân. CreateRoom do chỗ gọi tự ghi log (kèm tên buổi).
func wrapLivekitAdminError(addr, op, roomName string, err error) error {
	if err == nil {
		return nil
	}
	var already *livekitAdminError
	if errors.As(err, &already) {
		return err
	}
	kind := classifyCreateRoomError(err)
	// Phòng đã không còn khi xoá/kick là kết quả mong muốn, không phải sự cố cấu hình.
	if !(isLivekitRoomNotFound(err) && (op == "DeleteRoom" || op == "RemoveParticipant")) && op != "CreateRoom" {
		logLivekitAdminFailure(addr, op, roomName, kind, err)
	}
	return &livekitAdminError{kind: kind, cause: err}
}

func logLivekitAdminFailure(addr, op, roomName string, kind, err error) {
	switch kind {
	case ErrLivekitNotConfigured:
		log.Printf("[LIVEKIT] %s phòng %s thất bại: LiveKit chưa cấu hình (thiếu LIVEKIT_API_KEY/LIVEKIT_API_SECRET/LIVEKIT_NODE_IP/LIVEKIT_NODE_PORT)", op, roomName)
	case ErrLivekitUnavailable:
		log.Printf("[LIVEKIT] %s phòng %s thất bại: không kết nối được LiveKit tại %s (LIVEKIT_NODE_IP:LIVEKIT_NODE_PORT): %v", op, roomName, addr, err)
	default:
		log.Printf("[LIVEKIT] %s phòng %s thất bại: LiveKit tại %s từ chối yêu cầu (kiểm tra LIVEKIT_API_KEY/LIVEKIT_API_SECRET và địa chỉ có đúng máy LiveKit của mình): %v", op, roomName, addr, err)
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

// Mã, lý do và câu tiếng Việt hiển thị cho người dùng khi một lệnh LiveKit hỏng (mở phòng, duyệt chia sẻ, mute, kết thúc...).
// Lý do (trường "reason") để người vận hành phân biệt thiếu cấu hình / không gọi được / LiveKit từ chối.
const (
	LivekitReasonNotConfigured = "LIVEKIT_NOT_CONFIGURED"
	LivekitReasonUnreachable   = "LIVEKIT_UNREACHABLE"
	LivekitReasonRequestFailed = "LIVEKIT_REQUEST_FAILED"

	livekitUnavailableMessage   = "Dịch vụ học trực tuyến hiện chưa sẵn sàng. Vui lòng thử lại sau hoặc liên hệ quản trị viên."
	livekitRequestFailedMessage = "Dịch vụ học trực tuyến từ chối yêu cầu. Vui lòng thử lại sau hoặc liên hệ quản trị viên."
)

// LivekitFailureKnownError ánh xạ lỗi của lệnh LiveKit (đã phân loại bởi wrapLivekitAdminError / classifyCreateRoomError)
// sang lỗi nghiệp vụ có status, code và reason ổn định; nil nếu err không phải lỗi LiveKit. Dùng chung cho handler livestream
// và "Dạy ngay" để mọi nơi trả cùng một dạng lỗi, không còn 500 thô hay lỗi nuốt mất lý do.
func LivekitFailureKnownError(err error) *apperr.KnownError {
	switch {
	case errors.Is(err, ErrLivekitNotConfigured):
		return livekitKnownError(503, "ERR_LIVE_UNAVAILABLE", LivekitReasonNotConfigured, livekitUnavailableMessage)
	case errors.Is(err, ErrLivekitUnavailable):
		return livekitKnownError(503, "ERR_LIVE_UNAVAILABLE", LivekitReasonUnreachable, livekitUnavailableMessage)
	case errors.Is(err, ErrLivekitRequestFailed):
		return livekitKnownError(502, "ERR_LIVE_ROOM_FAILED", LivekitReasonRequestFailed, livekitRequestFailedMessage)
	}
	return nil
}

func livekitKnownError(status int, code, reason, message string) *apperr.KnownError {
	return (&apperr.KnownError{Status: status, Code: code, Message: message}).WithFields(map[string]any{"reason": reason})
}
