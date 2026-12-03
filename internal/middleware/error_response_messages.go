package middleware

import (
	"fmt"
	"net/http"
	"regexp"
)

// Mã và câu mặc định của body lỗi chuẩn {code, message}. Mã mặc định chỉ dùng khi handler không gửi `code`; chọn đúng các mã
// "chung" web đã biết (ERR_VALIDATION, ERR_NOT_FOUND, ...: web xét message trước code) hoặc mã web chưa có trong bảng dịch,
// để thêm `code` không đổi câu web đang hiện.

// GenericErrorMessage: câu cho mọi lỗi 5xx không xác định; chi tiết thật chỉ nằm trong log server.
const GenericErrorMessage = "Đã có lỗi xảy ra, vui lòng thử lại."

// ValidationErrorCode: lỗi dữ liệu đầu vào theo từng trường (body có `errors: [{field, message}]`).
const ValidationErrorCode = "ERR_VALIDATION"

// bareCodePattern: chuỗi là MÃ MÁY (LIVESTREAM_STATE_CONFLICT, KICKED), không phải câu đọc được. Tối thiểu 4 ký tự để không
// nhầm "OK".
var bareCodePattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{3,}(_[A-Z0-9]+)*$`)

func isBareCode(s string) bool { return bareCodePattern.MatchString(s) }

// codeMessages: câu tiếng Việt cho các mã mà handler cũ chỉ gửi mã trần (trong `message` hoặc `error`), không kèm câu đọc được.
var codeMessages = map[string]string{
	"LIVESTREAM_STATE_CONFLICT":   "Buổi học trực tuyến đang ở trạng thái không cho phép thao tác này. Hãy tải lại trang rồi thử lại.",
	"LESSON_LOCKED":               "Bài học đang bị khoá. Hãy hoàn thành các bài trước để mở khoá.",
	"LESSON_HAS_NO_VIDEO":         "Bài học này chưa có video.",
	"ATTENDANCE_ALREADY_RECORDED": "Học viên này đã được điểm danh ở buổi học này. Hãy sửa bản điểm danh đã có thay vì tạo mới.",
	"CLASS_ARCHIVED":              "Lớp đã lưu trữ nên chỉ xem được. Hãy mở lại lớp để chỉnh sửa.",
	"NOT_SESSION_MEMBER":          "Bạn không thuộc buổi học này.",
	"NOT_SESSION_HOST":            "Chỉ giáo viên chủ trì buổi học mới làm được thao tác này.",
	"KICKED":                      "Bạn đã bị mời ra khỏi buổi học.",
	"WHITEBOARD_LOCKED":           "Bảng trắng đang bị khoá.",
	"CANNOT_KICK_HOST":            "Không thể mời giáo viên chủ trì ra khỏi buổi học.",
	"RECORDING_ACTIVE":            "Buổi học đang được ghi hình rồi.",
	"RECORDING_UNAVAILABLE":       "Chức năng ghi hình chưa được bật trên máy chủ.",
}

var statusCodes = map[int]string{
	http.StatusBadRequest:            "ERR_INVALID_REQUEST",
	http.StatusUnauthorized:          "ERR_UNAUTHORIZED",
	http.StatusForbidden:             "ERR_FORBIDDEN",
	http.StatusNotFound:              "ERR_NOT_FOUND",
	http.StatusMethodNotAllowed:      "ERR_METHOD_NOT_ALLOWED",
	http.StatusRequestTimeout:        "ERR_TIMEOUT",
	http.StatusConflict:              "ERR_CONFLICT",
	http.StatusGone:                  "ERR_GONE",
	http.StatusRequestEntityTooLarge: "ERR_PAYLOAD_TOO_LARGE",
	http.StatusUnsupportedMediaType:  "ERR_UNSUPPORTED_MEDIA_TYPE",
	http.StatusUnprocessableEntity:   ValidationErrorCode,
	http.StatusUpgradeRequired:       "ERR_UPGRADE_REQUIRED",
	http.StatusTooManyRequests:       "ERR_RATE_LIMITED",
	http.StatusNotImplemented:        "ERR_NOT_IMPLEMENTED",
	http.StatusBadGateway:            "ERR_BAD_GATEWAY",
	http.StatusServiceUnavailable:    "ERR_SERVICE_UNAVAILABLE",
	http.StatusGatewayTimeout:        "ERR_TIMEOUT",
}

var statusMessages = map[int]string{
	http.StatusBadRequest:            "Yêu cầu không hợp lệ, vui lòng kiểm tra lại thông tin.",
	http.StatusUnauthorized:          "Không xác thực được tài khoản. Vui lòng kiểm tra thông tin đăng nhập hoặc đăng nhập lại.",
	http.StatusForbidden:             "Bạn không có quyền thực hiện thao tác này.",
	http.StatusNotFound:              "Không tìm thấy dữ liệu, có thể đã bị xoá.",
	http.StatusMethodNotAllowed:      "Thao tác này không được hỗ trợ.",
	http.StatusRequestTimeout:        "Yêu cầu mất quá nhiều thời gian, vui lòng thử lại.",
	http.StatusConflict:              "Thao tác xung đột với dữ liệu hiện có. Hãy tải lại rồi thử lại.",
	http.StatusGone:                  "Dữ liệu này không còn tồn tại.",
	http.StatusRequestEntityTooLarge: "Dữ liệu gửi lên quá lớn.",
	http.StatusUnsupportedMediaType:  "Định dạng dữ liệu gửi lên không được hỗ trợ.",
	http.StatusUnprocessableEntity:   "Dữ liệu gửi lên không hợp lệ, vui lòng kiểm tra lại.",
	http.StatusUpgradeRequired:       "Địa chỉ này chỉ nhận kết nối thời gian thực (WebSocket).",
	http.StatusTooManyRequests:       "Bạn thao tác quá nhanh. Vui lòng thử lại sau ít phút.",
	http.StatusNotImplemented:        "Chức năng này chưa được hỗ trợ.",
	http.StatusServiceUnavailable:    "Dịch vụ đang tạm thời gián đoạn, vui lòng thử lại sau.",
}

// unknownClientErrorMessage: 4xx không có trong bảng; không dùng câu của 400 vì lỗi có thể không do dữ liệu nhập.
const unknownClientErrorMessage = "Máy chủ không chấp nhận yêu cầu này."

// defaultCode: mã chung theo HTTP status (400 có danh sách lỗi trường thì là ERR_VALIDATION).
func defaultCode(status int, hasFieldErrors bool) string {
	if status == http.StatusBadRequest && hasFieldErrors {
		return ValidationErrorCode
	}
	if code, ok := statusCodes[status]; ok {
		return code
	}
	if status >= 500 {
		return "ERR_INTERNAL"
	}
	return fmt.Sprintf("ERR_CLIENT_%d", status)
}

// defaultMessage: câu tiếng Việt theo mã đã biết, rồi theo HTTP status.
func defaultMessage(status int, code string) string {
	if msg, ok := codeMessages[code]; ok {
		return msg
	}
	if msg, ok := statusMessages[status]; ok {
		return msg
	}
	if status >= 500 {
		return GenericErrorMessage
	}
	return unknownClientErrorMessage
}
