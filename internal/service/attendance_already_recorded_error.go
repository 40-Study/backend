package service

import (
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
)

// AttendanceAlreadyRecordedCode: ghi điểm danh cho học viên đã có bản điểm danh ở buổi đó (409). Mã riêng để client phân biệt
// với 409 khác của lớp (CLASS_ARCHIVED, ...) mà không phải so chuỗi "already recorded".
const AttendanceAlreadyRecordedCode = "ATTENDANCE_ALREADY_RECORDED"

const attendanceAlreadyRecordedMessage = "Học viên này đã được điểm danh ở buổi học này. Hãy sửa bản điểm danh đã có thay vì tạo mới."

// NewAttendanceAlreadyRecordedError: 409 ATTENDANCE_ALREADY_RECORDED kèm student_id. Giữ câu tiếng Anh cũ ở `error` cho client cũ
// đang nhận diện lỗi này theo chuỗi.
func NewAttendanceAlreadyRecordedError(studentID uuid.UUID) error {
	return apperr.ConflictCode(AttendanceAlreadyRecordedCode, attendanceAlreadyRecordedMessage).WithFields(map[string]any{
		"error":      "attendance already recorded for student " + studentID.String(),
		"student_id": studentID.String(),
	})
}
