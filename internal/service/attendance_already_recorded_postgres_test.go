package service

// Postgres thật: ghi điểm danh lần hai cho cùng học viên ở cùng buổi (đơn lẻ và hàng loạt) trả 409 với mã riêng
// ATTENDANCE_ALREADY_RECORDED, phân biệt được với 409 CLASS_ARCHIVED mà không phải so chuỗi "already recorded".

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
)

func TestMarkAttendance_DuplicateHasStableConflictCode(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	ended := e.session(t, ictDateOffset(-1), "08:00", "09:00", nil)
	student := e.enrolled(t)
	in := dto.MarkAttendanceDTO{StudentID: student.ID.String(), Status: "present"}

	if _, err := e.svc.MarkAttendance(ctx, ended.ID, in, e.coTeacher.ID, false); err != nil {
		t.Fatalf("lần đầu: %v", err)
	}
	assertAlreadyRecorded := func(name string, err error) {
		t.Helper()
		var known *apperr.KnownError
		if !errors.As(err, &known) {
			t.Fatalf("%s: err=%v, muốn *apperr.KnownError", name, err)
		}
		if known.Status != http.StatusConflict || known.Code != AttendanceAlreadyRecordedCode || known.Message == "" {
			t.Fatalf("%s: %+v, muốn 409 %s", name, known, AttendanceAlreadyRecordedCode)
		}
		if known.Fields["student_id"] != student.ID.String() {
			t.Fatalf("%s: student_id=%v", name, known.Fields["student_id"])
		}
	}
	_, err := e.svc.MarkAttendance(ctx, ended.ID, in, e.coTeacher.ID, false)
	assertAlreadyRecorded("đơn lẻ", err)

	bulk := dto.BulkMarkAttendanceDTO{Attendances: []dto.MarkAttendanceDTO{in}}
	_, err = e.svc.BulkMarkAttendance(ctx, ended.ID, bulk, e.coTeacher.ID, false)
	assertAlreadyRecorded("hàng loạt", err)
}
