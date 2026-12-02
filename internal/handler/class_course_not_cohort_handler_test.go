package handler

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/service"
)

// Tạo/chuyển lớp vào khoá tự học trả 422 kèm mã COURSE_NOT_COHORT và thông điệp tiếng Việt (web đọc code/message).
func TestClassErrorMapping_CourseNotCohort(t *testing.T) {
	err := fmt.Errorf("create class: %w", service.ErrCourseNotCohort)
	if got := classErrorStatus(err); got != fiber.StatusUnprocessableEntity {
		t.Errorf("status = %d, muốn 422", got)
	}
	body := classErrorBody(err)
	if body["code"] != "COURSE_NOT_COHORT" {
		t.Errorf("code = %v, muốn COURSE_NOT_COHORT", body["code"])
	}
	if msg, _ := body["message"].(string); msg == "" || msg == "course not found" {
		t.Errorf("message = %q, muốn thông điệp tiếng Việt của lỗi", msg)
	}
	if got := classErrorStatus(errors.New("lỗi khác")); got != 0 {
		t.Errorf("lỗi lạ phải để nguyên (0), có %d", got)
	}
}

// Sĩ số thấp hơn số học viên và khoảng ngày ngược: 422 kèm mã ổn định và thông điệp tiếng Việt.
func TestClassErrorMapping_UpdateRules(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{
		{service.ErrClassCapacityBelowEnrolled, "CLASS_CAPACITY_BELOW_ENROLLED"},
		{service.ErrClassInvalidDateRange, "CLASS_INVALID_DATE_RANGE"},
	} {
		wrapped := fmt.Errorf("update class: %w", c.err)
		if got := classErrorStatus(wrapped); got != fiber.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, muốn 422", c.code, got)
		}
		body := classErrorBody(wrapped)
		if body["code"] != c.code {
			t.Errorf("code = %v, muốn %s", body["code"], c.code)
		}
		if msg, _ := body["message"].(string); msg == "" {
			t.Errorf("%s: thiếu message", c.code)
		}
	}
}
