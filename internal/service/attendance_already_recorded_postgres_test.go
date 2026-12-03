package service

// Postgres thật: ghi điểm danh lần hai cho cùng học viên ở cùng buổi (đơn lẻ và hàng loạt) trả 409 với mã riêng
// ATTENDANCE_ALREADY_RECORDED, phân biệt được với 409 CLASS_ARCHIVED mà không phải so chuỗi "already recorded".

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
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

// raceAttendanceRepo: bước kiểm tra "đã điểm danh chưa" luôn thấy trống, như khi hai request song song cùng qua bước đó trước khi
// lượt kia kịp ghi. Lần ghi thứ hai vì vậy chạm unique index idx_session_student thật của Postgres.
type raceAttendanceRepo struct {
	repository.ScheduleRepositoryInterface
	checks int
}

func (r *raceAttendanceRepo) GetAttendanceBySessionAndStudent(ctx context.Context, sessionID, studentID uuid.UUID) (*model.SessionAttendance, error) {
	r.checks++
	if r.checks%2 == 1 { // bước kiểm tra trước khi ghi: giả như lượt kia chưa ghi xong
		return nil, nil
	}
	return r.ScheduleRepositoryInterface.GetAttendanceBySessionAndStudent(ctx, sessionID, studentID)
}

func TestMarkAttendance_ConcurrentDuplicateInsertGetsSameConflictCode(t *testing.T) {
	e := newTeacherScheduleEnv(t)
	ctx := context.Background()
	ended := e.session(t, ictDateOffset(-1), "08:00", "09:00", nil)
	student := e.enrolled(t)
	in := dto.MarkAttendanceDTO{StudentID: student.ID.String(), Status: "present"}
	if _, err := e.svc.MarkAttendance(ctx, ended.ID, in, e.coTeacher.ID, false); err != nil {
		t.Fatalf("lần đầu: %v", err)
	}
	e.svc.repo = &raceAttendanceRepo{ScheduleRepositoryInterface: e.svc.repo}

	for name, call := range map[string]func() error{
		"đơn lẻ": func() error { _, err := e.svc.MarkAttendance(ctx, ended.ID, in, e.coTeacher.ID, false); return err },
		"hàng loạt": func() error {
			_, err := e.svc.BulkMarkAttendance(ctx, ended.ID, dto.BulkMarkAttendanceDTO{Attendances: []dto.MarkAttendanceDTO{in}}, e.coTeacher.ID, false)
			return err
		},
	} {
		e.svc.repo.(*raceAttendanceRepo).checks = 0
		var known *apperr.KnownError
		err := call()
		if !errors.As(err, &known) || known.Status != http.StatusConflict || known.Code != AttendanceAlreadyRecordedCode {
			t.Fatalf("%s: err=%v, muốn 409 %s (vi phạm unique khi ghi song song)", name, err, AttendanceAlreadyRecordedCode)
		}
		if known.Fields["student_id"] != student.ID.String() {
			t.Fatalf("%s: student_id=%v", name, known.Fields["student_id"])
		}
	}
}
