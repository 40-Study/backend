package service

import (
	"net/http"

	"study.com/v1/internal/apperr"
)

// Luật gỡ học viên khỏi lớp (DELETE /classes/:id/students/:studentId, cũng là /courses/:course_id/classes/:id/students/...),
// chốt 05/12/2026 để bảo vệ quyền lợi học viên:
//   - giảng viên (kể cả trợ giảng), chủ khoá, người tạo lớp, chủ/quản trị tổ chức KHÔNG được gỡ học viên: 403;
//   - admin hệ thống chỉ gỡ được học viên CHƯA thanh toán khoá của lớp; đã thanh toán thì không ai gỡ được: 409.
//
// Không có hoàn tiền; học viên không muốn học nữa thì thôi không vào lớp.
const (
	// ClassStudentRemoveForbiddenCode: người gọi không phải admin hệ thống.
	ClassStudentRemoveForbiddenCode = "CLASS_STUDENT_REMOVE_FORBIDDEN"
	// ClassStudentPaidCode: học viên đã thanh toán khoá của lớp.
	ClassStudentPaidCode = "CLASS_STUDENT_PAID"
)

// ErrClassStudentRemoveForbidden: 403 CLASS_STUDENT_REMOVE_FORBIDDEN.
var ErrClassStudentRemoveForbidden = &apperr.KnownError{
	Status:  http.StatusForbidden,
	Code:    ClassStudentRemoveForbiddenCode,
	Message: "Giảng viên và tổ chức không được gỡ học viên khỏi lớp để bảo vệ quyền lợi của học viên.",
}

// ErrClassStudentPaid: 409 CLASS_STUDENT_PAID.
var ErrClassStudentPaid = &apperr.KnownError{
	Status:  http.StatusConflict,
	Code:    ClassStudentPaidCode,
	Message: "Học viên đã thanh toán khoá học của lớp này nên không thể gỡ khỏi lớp.",
}
