package service

import (
	"context"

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

// mapAttendanceUniqueViolation: hai lượt ghi điểm danh song song (bấm hai lần, client tự thử lại sau timeout) cùng qua bước kiểm
// tra "đã có chưa" rồi lượt sau vấp unique index idx_session_student (bảng session_attendances không có unique nào khác ngoài
// khoá chính tự sinh). Đổi lỗi đó thành cùng 409 ATTENDANCE_ALREADY_RECORDED như nhánh kiểm tra trước, kèm đúng học viên bị trùng.
func (s *ScheduleService) mapAttendanceUniqueViolation(ctx context.Context, sessionID uuid.UUID, studentIDs []uuid.UUID, err error) error {
	if !isUniqueViolation(err) || len(studentIDs) == 0 {
		return err
	}
	for _, id := range studentIDs {
		if existing, lookupErr := s.repo.GetAttendanceBySessionAndStudent(ctx, sessionID, id); lookupErr == nil && existing != nil {
			return NewAttendanceAlreadyRecordedError(id)
		}
	}
	return NewAttendanceAlreadyRecordedError(studentIDs[0])
}
