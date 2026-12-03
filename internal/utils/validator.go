package utils

import (
	"net/url"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"
)

var validate *validator.Validate

func init() {
	validate = validator.New()
	// Lỗi validate nêu tên trường theo JSON client gửi (memory_limit), không phải tên struct Go (MemoryLimit).
	validate.RegisterTagNameFunc(requestFieldName)

	// Register custom URL validation
	validate.RegisterValidation("safe_url", validateSafeURL)
	// user_name: luật SSOT cho đăng ký và sửa hồ sơ (utils.UserNamePattern), không cho '@'.
	// strong_password: chính sách mật khẩu mới duy nhất (utils.IsStrongPassword).
	validate.RegisterValidation("strong_password", func(fl validator.FieldLevel) bool {
		return IsStrongPassword(fl.Field().String())
	})
	validate.RegisterValidation("user_name", func(fl validator.FieldLevel) bool {
		return IsValidUserName(fl.Field().String())
	})
}

// requestFieldName: tên trường theo tag json (rồi query, form) của DTO; không có tag thì snake_case của tên Go.
func requestFieldName(fld reflect.StructField) string {
	for _, key := range []string{"json", "query", "form"} {
		name := strings.SplitN(fld.Tag.Get(key), ",", 2)[0]
		if name == "-" {
			break
		}
		if name != "" {
			return name
		}
	}
	return toSnakeCase(fld.Name)
}

// validateSafeURL validates that a URL is safe (http/https only, no javascript/data URIs)
func validateSafeURL(fl validator.FieldLevel) bool {
	urlStr := fl.Field().String()
	if urlStr == "" {
		return true // Empty is valid, use "required" tag for mandatory
	}

	parsedURL, err := url.Parse(urlStr)
	if err != nil {
		return false
	}

	// Only allow http and https schemes
	scheme := strings.ToLower(parsedURL.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}

	// Must have a host
	if parsedURL.Host == "" {
		return false
	}

	return true
}

// ValidationError represents a single validation error
type ValidationError struct {
	Field   string `json:"field"`
	Tag     string `json:"tag"`
	Message string `json:"message"`
}

// ValidateStruct validates a struct and returns a slice of validation errors
func ValidateStruct(s interface{}) []ValidationError {
	var errors []ValidationError

	err := validate.Struct(s)
	if err != nil {
		for _, err := range err.(validator.ValidationErrors) {
			var element ValidationError
			element.Field = err.Field()
			element.Tag = err.Tag()
			element.Message = getErrorMessage(err)
			errors = append(errors, element)
		}
	}

	return errors
}

// getErrorMessage: câu tiếng Việt cho một lỗi validate, nêu tên trường (nhãn tiếng Việt khi có, xem validator_field_labels.go)
// và đúng giới hạn. Câu này hiện thẳng cho người dùng ở web và mobile nên không bao giờ chứa tên struct Go hay câu của validator.
func getErrorMessage(err validator.FieldError) string {
	label := FieldLabel(err.Field())
	p := err.Param()

	switch err.Tag() {
	case "required", "required_if", "required_unless", "required_with", "required_without":
		return label + " không được để trống."
	case "email":
		return label + " không đúng định dạng email."
	case "min":
		return label + sizeBound(err, "tối thiểu", "phải lớn hơn hoặc bằng")
	case "max":
		return label + sizeBound(err, "tối đa", "phải nhỏ hơn hoặc bằng")
	case "len":
		return label + sizeBound(err, "phải đúng", "phải bằng")
	case "gt":
		return label + " phải lớn hơn " + p + "."
	case "gte":
		return label + " phải lớn hơn hoặc bằng " + p + "."
	case "lt":
		return label + " phải nhỏ hơn " + p + "."
	case "lte":
		return label + " phải nhỏ hơn hoặc bằng " + p + "."
	case "uuid", "uuid4":
		return label + " không phải mã định danh hợp lệ."
	case "e164":
		return label + " không đúng định dạng số điện thoại quốc tế (ví dụ +84912345678)."
	case "alphanum":
		return label + " chỉ được gồm chữ không dấu và số."
	case "numeric", "number":
		return label + " chỉ được gồm chữ số."
	case "user_name":
		return "Tên đăng nhập gồm 3-30 ký tự: chữ không dấu, số hoặc dấu gạch dưới (_). Không dùng @ hay email"
	case "strong_password":
		return PasswordPolicyMessage
	case "oneof":
		return label + " chỉ nhận một trong các giá trị: " + strings.Join(strings.Fields(p), ", ") + "."
	case "datetime":
		return label + " không đúng định dạng ngày giờ (" + p + ")."
	case "eqfield":
		return label + " phải trùng với " + FieldLabel(toSnakeCase(p)) + "."
	case "nefield":
		return label + " phải khác " + FieldLabel(toSnakeCase(p)) + "."
	case "gtfield", "gtefield":
		return label + " phải lớn hơn (hoặc sau) " + FieldLabel(toSnakeCase(p)) + "."
	case "containsany":
		return label + " phải chứa ít nhất một ký tự đặc biệt."
	case "safe_url", "url", "http_url":
		return label + " phải là đường dẫn http hoặc https hợp lệ."
	case "dive", "unique":
		return label + " có phần tử không hợp lệ hoặc bị trùng."
	default:
		return label + " không hợp lệ."
	}
}

// sizeBound dựng vế sau của câu min/max/len theo kiểu dữ liệu: chuỗi tính theo ký tự, danh sách theo mục, số theo giá trị.
// Trước đây số tiền/số lượt cũng báo "at least 0 characters" (B-21, QA hồi quy 03/10).
func sizeBound(err validator.FieldError, sizeWord, numberWord string) string {
	switch err.Kind() {
	case reflect.String:
		return " " + sizeWord + " " + err.Param() + " ký tự."
	case reflect.Slice, reflect.Array, reflect.Map:
		return " " + sizeWord + " " + err.Param() + " mục."
	default:
		return " " + numberWord + " " + err.Param() + "."
	}
}

// toSnakeCase converts a string from PascalCase/camelCase to snake_case
// Handles consecutive uppercase (e.g., "InstructorID" -> "instructor_id", "HTTPServer" -> "http_server")
// và số nhiều của từ viết tắt ("PermissionIDs" -> "permission_ids", không phải "permission_i_ds").
func toSnakeCase(str string) string {
	var result strings.Builder
	runes := []rune(str)
	for i, r := range runes {
		if i > 0 && r >= 'A' && r <= 'Z' {
			// Add underscore only if:
			// - Previous char is lowercase, OR
			// - Next char exists and is lowercase (handles "HTTPServer" -> "http_server")
			prevLower := runes[i-1] >= 'a' && runes[i-1] <= 'z'
			nextLower := i+1 < len(runes) && runes[i+1] >= 'a' && runes[i+1] <= 'z'
			// Chữ "s" cuối từ ngay sau viết tắt chỉ là dấu số nhiều, không mở từ mới.
			if nextLower && runes[i+1] == 's' && (i+2 >= len(runes) || !isLowerRune(runes[i+2])) && !prevLower {
				nextLower = false
			}
			if prevLower || nextLower {
				result.WriteRune('_')
			}
		}
		result.WriteRune(r)
	}
	return strings.ToLower(result.String())
}

func isLowerRune(r rune) bool { return r >= 'a' && r <= 'z' }

func NormalizeEmail(email string) string {
	return strings.TrimSpace(strings.ToLower(email))
}

func NormalizePhone(phone string) string {
	return strings.TrimSpace(phone)
}

func NompareEmails(email1, email2 string) bool {
	return strings.EqualFold(NormalizeEmail(email1), NormalizeEmail(email2))
}
