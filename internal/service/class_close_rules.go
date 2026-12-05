package service

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// Luật đóng/xoá lớp còn học viên (chốt 05/12/2026, cùng tinh thần luật gỡ học viên ở class_student_remove_rules.go):
//   - "Đóng" = chuyển sang lưu trữ (từ trạng thái khác), hoặc chuyển lớp đang hoạt động về nháp. Mở lại lớp lưu trữ không phải đóng.
//   - Lớp còn học viên đang học (student_classes.status = active): giảng viên, trợ giảng, chủ khoá, chủ/quản trị tổ chức không
//     đóng và không xoá được lớp (409 CLASS_HAS_STUDENTS). Ngoại lệ: lớp ĐÃ qua ngày kết thúc thì được lưu trữ (học viên vẫn xem
//     lại điểm, điểm danh); xoá thì vẫn chặn.
//   - Admin hệ thống chỉ bị chặn khi trong lớp có học viên đã thanh toán khoá của lớp (409 CLASS_HAS_PAID_STUDENTS), cùng ngoại lệ
//     lưu trữ lớp đã kết thúc.
//   - Không đặt được ngày kết thúc về quá khứ khi lớp còn học viên, nếu không thì "đặt ngày kết thúc hôm qua rồi lưu trữ" lách được
//     luật (409 CLASS_END_DATE_PAST_WITH_STUDENTS).
const (
	ClassHasStudentsCode             = "CLASS_HAS_STUDENTS"
	ClassHasPaidStudentsCode         = "CLASS_HAS_PAID_STUDENTS"
	ClassEndDatePastWithStudentsCode = "CLASS_END_DATE_PAST_WITH_STUDENTS"
)

// ErrClassHasStudents: 409 CLASS_HAS_STUDENTS.
var ErrClassHasStudents = &apperr.KnownError{
	Status:  http.StatusConflict,
	Code:    ClassHasStudentsCode,
	Message: "Lớp đang có học viên nên không thể đóng hoặc xoá. Lớp đã qua ngày kết thúc thì có thể lưu trữ.",
}

// ErrClassHasPaidStudents: 409 CLASS_HAS_PAID_STUDENTS.
var ErrClassHasPaidStudents = &apperr.KnownError{
	Status:  http.StatusConflict,
	Code:    ClassHasPaidStudentsCode,
	Message: "Lớp có học viên đã thanh toán khoá học nên không thể đóng hoặc xoá. Lớp đã qua ngày kết thúc thì có thể lưu trữ.",
}

// ErrClassEndDatePastWithStudents: 409 CLASS_END_DATE_PAST_WITH_STUDENTS.
var ErrClassEndDatePastWithStudents = &apperr.KnownError{
	Status:  http.StatusConflict,
	Code:    ClassEndDatePastWithStudentsCode,
	Message: "Lớp đang có học viên nên không thể đặt ngày kết thúc về quá khứ.",
}

// guardClassWithStudents chặn đóng/xoá lớp còn học viên. archiveEnded: thao tác là lưu trữ một lớp đã qua ngày kết thúc (được phép).
func (s *ClassService) guardClassWithStudents(ctx context.Context, classID uuid.UUID, isAdmin, archiveEnded bool) error {
	if archiveEnded {
		return nil
	}
	active, paid, err := s.classRepo.ActiveStudentSummary(ctx, classID)
	if err != nil {
		return err
	}
	switch {
	case active == 0:
		return nil
	case !isAdmin:
		return ErrClassHasStudents
	case paid > 0:
		return ErrClassHasPaidStudents
	}
	return nil
}

// isClosingTransition: đổi trạng thái from -> to có phải "đóng" lớp không.
func isClosingTransition(from, to string) bool {
	if from == to {
		return false
	}
	return to == classStatusArchived || (to == "draft" && from == "active")
}

// classEndedBeforeUpdate: lớp (trạng thái và ngày kết thúc ĐÃ LƯU, trước request) đã qua ngày kết thúc.
func classEndedBeforeUpdate(stored model.Class, now time.Time) bool {
	return isClassEnded(&stored, now)
}
