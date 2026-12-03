package middleware

import (
	"regexp"
	"strings"

	"study.com/v1/internal/utils"
)

// Nhận diện chuỗi lỗi nội bộ (Go runtime/stdlib, driver SQL/GORM, validator, hạ tầng) mà nhiều handler cũ đưa thẳng vào body qua
// err.Error(). Những chuỗi này không bao giờ được tới client: middleware thay bằng câu tiếng Việt và chỉ ghi bản gốc vào log.
// Câu nghiệp vụ tiếng Anh viết sẵn (vd "course already in cart") KHÔNG phải rò rỉ: web đang dịch theo đúng câu đó.

// leakMarkers: khớp phân biệt hoa thường, vì các mẫu này có dạng cố định của thư viện sinh ra.
var leakMarkers = []string{
	// go-playground/validator: "Key: 'CreateExerciseDTO.MemoryLimit' Error:Field validation for 'MemoryLimit' failed on the 'max' tag"
	"Key: '", "Error:Field validation",
	// PostgreSQL / pgx / lib/pq / GORM / database/sql
	"SQLSTATE", "pq: ", "pgconn", "ERROR: ", "duplicate key value", "violates ", "relation \"", "column \"",
	"syntax error at", "invalid input syntax", "value too long for type", "sql: ", "record not found",
	"no rows in result set", "deadlock detected", "gorm",
	// Go stdlib / runtime / thư viện
	"invalid UUID", "uuid: ", "json: ", "cannot unmarshal", "unexpected end of JSON", "invalid character '", "strconv.",
	"parsing time", "runtime error", "nil pointer", "goroutine ", "panic", "context deadline exceeded", "context canceled",
	"dial tcp", "connection refused", "i/o timeout", "broken pipe", "unexpected EOF", "no such host", "x509: ", "tls: ",
	"redis: ", "multipart: ", "schema: ", "http: ", "Go struct field",
}

// IsLeakingErrorText: s là chuỗi lỗi nội bộ, không được đưa cho client.
func IsLeakingErrorText(s string) bool {
	if s == "EOF" || strings.HasSuffix(s, ": EOF") {
		return true
	}
	for _, m := range leakMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// unmarshalTypePattern: "json: cannot unmarshal string into Go struct field CreateExerciseDTO.memory_limit of type int".
// Tên trường trong câu này là tên JSON (encoding/json dùng tag), lấy phần sau dấu chấm cuối.
var unmarshalTypePattern = regexp.MustCompile(`Go struct field (?:[A-Za-z0-9_]+\.)*([A-Za-z0-9_]+) of type (\S+)`)

// unmarshalFieldError: lỗi giải mã JSON do SAI KIỂU một trường -> {field, message} tiếng Việt; ok=false khi không xác định
// được trường (JSON hỏng, ...).
func unmarshalFieldError(s string) (field, message string, ok bool) {
	m := unmarshalTypePattern.FindStringSubmatch(s)
	if m == nil {
		return "", "", false
	}
	field, goType := m[1], m[2]
	label := utils.FieldLabel(field)
	switch {
	case strings.HasPrefix(goType, "[]"):
		return field, label + " phải là một danh sách.", true
	case strings.Contains(goType, "int"), strings.Contains(goType, "float"), strings.Contains(goType, "Decimal"):
		return field, label + " phải là số hợp lệ.", true
	case goType == "string":
		return field, label + " phải là chuỗi ký tự.", true
	case goType == "bool":
		return field, label + " chỉ nhận true hoặc false.", true
	default:
		return field, label + " sai kiểu dữ liệu.", true
	}
}
