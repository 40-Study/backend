package service

import (
	"net/http"

	"study.com/v1/internal/apperr"
)

// Hai luật cho PUT /classes/:id (cũng là PUT /courses/:course_id/classes/:id). Cả hai là 422 kèm mã ổn định để web hiện câu
// tiếng Việt thay vì so khớp chuỗi.
const (
	// ClassCapacityBelowEnrolledCode: max_students nhỏ hơn số học viên đang giữ chỗ trong lớp.
	ClassCapacityBelowEnrolledCode = "CLASS_CAPACITY_BELOW_ENROLLED"
	// ClassInvalidDateRangeCode: ngày kết thúc trước ngày bắt đầu.
	ClassInvalidDateRangeCode = "CLASS_INVALID_DATE_RANGE"
)

// ErrClassCapacityBelowEnrolled: 422 CLASS_CAPACITY_BELOW_ENROLLED.
var ErrClassCapacityBelowEnrolled = &apperr.KnownError{
	Status:  http.StatusUnprocessableEntity,
	Code:    ClassCapacityBelowEnrolledCode,
	Message: "Sĩ số tối đa không được nhỏ hơn số học viên hiện có trong lớp. Hãy gỡ bớt học viên hoặc chọn sĩ số lớn hơn.",
}

// ErrClassInvalidDateRange: 422 CLASS_INVALID_DATE_RANGE.
var ErrClassInvalidDateRange = &apperr.KnownError{
	Status:  http.StatusUnprocessableEntity,
	Code:    ClassInvalidDateRangeCode,
	Message: "Ngày kết thúc không được trước ngày bắt đầu.",
}
