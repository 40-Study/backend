package service

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Thông báo 409 nêu lớp hiện tại và luật, không khuyên gỡ học viên (giảng viên / chủ tổ chức không có quyền gỡ).
func TestAlreadyInCourseClassErr_StatesFactWithoutAdvice(t *testing.T) {
	err := alreadyInCourseClassErr(uuid.New(), uuid.New(), "Lớp A", nil)
	if err.Code != ErrStudentAlreadyInCourseClassCode {
		t.Fatalf("mã lỗi %q", err.Code)
	}
	if !strings.Contains(err.Message, "Lớp A") || !strings.Contains(err.Message, "mỗi khoá chỉ học một lớp") {
		t.Errorf("thiếu tên lớp / luật: %q", err.Message)
	}
	if strings.Contains(err.Message, "chuyển") || strings.Contains(err.Message, "gỡ") {
		t.Errorf("không được khuyên chuyển / gỡ học viên: %q", err.Message)
	}
}
