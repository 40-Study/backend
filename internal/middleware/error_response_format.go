package middleware

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// Định dạng lỗi chung của API: mọi phản hồi lỗi (status >= 400) là JSON có `code` (mã ổn định để client rẽ nhánh) và `message`
// (câu tiếng Việt hiện thẳng cho người dùng); lỗi nhập liệu thêm `errors: [{field, message}]` với field là tên JSON.
//
// Làm ở MỘT chỗ thay vì sửa từng handler: hàng trăm handler cũ trả `{message, error: err.Error()}` với nhiều kiểu khác nhau,
// một số chỉ gửi mã trần ("LIVESTREAM_STATE_CONFLICT"). Middleware giữ tương thích ngược với client đang chạy:
//   - không đổi `code` handler đã gửi; chỉ thêm khi thiếu;
//   - giữ `error` (web đọc `error` trước `message`): câu nghiệp vụ tiếng Anh cũ được chép sang `error` khi `message` được thay
//     bằng câu tiếng Việt, để bảng dịch theo câu của web vẫn khớp; chỉ chuỗi lỗi nội bộ (Go/SQL/validator) bị thay;
//   - 403 có `message` là mã trần (NOT_SESSION_MEMBER, KICKED, ...) giữ nguyên `message` vì client phòng live đọc mã ở đó
//     (issue #58 §7.4); chỉ thêm `code` cùng giá trị.
// Chuỗi lỗi nội bộ bị thay chỉ được ghi vào log server.

// ErrorResponseFormat: đặt ĐẦU TIÊN trong chuỗi middleware (trước recover) để bao cả lỗi Go trả về, panic và 404 route.
func ErrorResponseFormat() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if err := c.Next(); err != nil {
			if sendErr := JSONErrorHandler(c, err); sendErr != nil {
				return sendErr
			}
		}
		normalizeErrorResponse(c)
		return nil
	}
}

// JSONErrorHandler: ErrorHandler của Fiber cho lỗi Go mà handler/middleware trả về (fiber.Error, panic đã recover, lỗi bất kỳ).
// Trước đây Fiber mặc định trả text thuần err.Error() (vd "runtime error: invalid memory address ...") với status 500.
func JSONErrorHandler(c *fiber.Ctx, err error) error {
	status := fiber.StatusInternalServerError
	var fe *fiber.Error
	if errors.As(err, &fe) {
		status = fe.Code
	}
	if status >= fiber.StatusInternalServerError {
		log.Printf("[ERROR] %s %s: %v", c.Method(), c.Path(), err)
	}
	code := defaultCode(status, false)
	return c.Status(status).JSON(fiber.Map{"code": code, "message": defaultMessage(status, code)})
}

// normalizeErrorResponse viết lại body lỗi JSON của response hiện tại về dạng chuẩn (xem normalizeErrorBody).
func normalizeErrorResponse(c *fiber.Ctx) {
	resp := c.Response()
	status := resp.StatusCode()
	if status < fiber.StatusBadRequest || resp.IsBodyStream() {
		return
	}
	if !strings.HasPrefix(string(resp.Header.ContentType()), fiber.MIMEApplicationJSON) {
		return
	}
	var body map[string]any
	dec := json.NewDecoder(bytes.NewReader(resp.Body()))
	dec.UseNumber() // giữ nguyên số lớn (số tiền, id số) khi ghi lại body
	if dec.Decode(&body) != nil || body == nil {
		return
	}
	leaks := normalizeErrorBody(status, body)
	for _, leak := range leaks {
		log.Printf("[ERROR-HIDDEN] %s %s %d: %s", c.Method(), c.Path(), status, leak)
	}
	out, err := json.Marshal(body)
	if err != nil {
		return
	}
	resp.SetBodyRaw(out)
}

// normalizeErrorBody sửa body tại chỗ: thêm `code`, đặt `message` tiếng Việt, thay chuỗi lỗi nội bộ. Trả các chuỗi nội bộ đã bị
// thay (để ghi log).
func normalizeErrorBody(status int, body map[string]any) (leaks []string) {
	code, _ := body["code"].(string)
	msg, _ := body["message"].(string)
	errText, errIsString := body["error"].(string)
	fieldErrs := fieldErrorList(body)
	// Kết quả chạy code (sandbox) đặt output của chương trình ở `error`; đó không phải lỗi của server.
	_, isRunResult := body["stderr"]

	errLeaked := false
	if errIsString && errText != "" && !isRunResult && isInternalText(status, errText) {
		leaks = append(leaks, errText)
		errLeaked = true
		if field, fmsg, ok := unmarshalFieldError(errText); ok && len(fieldErrs) == 0 {
			fieldErrs = []any{map[string]any{"field": field, "tag": "type", "message": fmsg}}
			body["errors"] = fieldErrs
		}
	}
	if msg != "" && isInternalText(status, msg) && !isBareCode(msg) {
		leaks = append(leaks, msg)
		msg = ""
	}
	leaks = append(leaks, sanitizeFieldErrors(fieldErrs)...)

	if code == "" {
		switch {
		case isBareCode(msg):
			code = msg
		case errIsString && isBareCode(errText):
			code = errText
		default:
			code = defaultCode(status, len(fieldErrs) > 0)
		}
		body["code"] = code
	}

	keepCodeMessage := status == fiber.StatusForbidden && isBareCode(msg)
	if !keepCodeMessage && !hasVietnamese(msg) {
		// Câu nghiệp vụ tiếng Anh (không phải mã, không phải lỗi nội bộ) chuyển sang `error` nếu trống, để client đang dịch theo
		// câu đó vẫn đọc được; body có lỗi theo trường thì không (web ưu tiên `error` hơn errors[0].message).
		if msg != "" && !isBareCode(msg) && body["error"] == nil && len(fieldErrs) == 0 && status < fiber.StatusInternalServerError {
			body["error"] = msg
		}
		msg = firstFieldMessage(fieldErrs)
		if msg == "" {
			msg = defaultMessage(status, code)
		}
		body["message"] = msg
	}
	if errLeaked {
		if keepCodeMessage {
			body["error"] = defaultMessage(status, code)
		} else {
			body["error"] = msg
		}
	}
	return leaks
}

// isInternalText: chuỗi lỗi nội bộ. Với 5xx mọi câu không phải tiếng Việt đều coi là nội bộ (lỗi server không do người dùng).
func isInternalText(status int, s string) bool {
	if IsLeakingErrorText(s) {
		return true
	}
	return status >= fiber.StatusInternalServerError && !hasVietnamese(s) && !isBareCode(s)
}

func fieldErrorList(body map[string]any) []any {
	list, _ := body["errors"].([]any)
	return list
}

// sanitizeFieldErrors: message của từng lỗi trường cũng không được chứa chuỗi nội bộ.
func sanitizeFieldErrors(list []any) (leaks []string) {
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if s, _ := m["message"].(string); s != "" && IsLeakingErrorText(s) {
			leaks = append(leaks, s)
			field, _ := m["field"].(string)
			m["message"] = "Giá trị của trường \"" + field + "\" không hợp lệ."
		}
	}
	return leaks
}

func firstFieldMessage(list []any) string {
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			if s, _ := m["message"].(string); hasVietnamese(s) {
				return s
			}
		}
	}
	return ""
}

// hasVietnamese: chuỗi có chữ có dấu (câu viết cho người dùng Việt). Lỗi kỹ thuật gần như luôn chỉ ASCII.
func hasVietnamese(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= 0xC0 }) >= 0
}
