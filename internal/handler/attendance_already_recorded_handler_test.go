package handler

// Ghi trùng điểm danh: 409 ATTENDANCE_ALREADY_RECORDED (khác 409 CLASS_ARCHIVED), message tiếng Việt, giữ câu tiếng Anh cũ ở
// `error` cho client cũ. Đi qua middleware định dạng lỗi như app thật.

import (
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
)

func TestMarkAttendance_DuplicateVsArchivedConflictCodes(t *testing.T) {
	actor, session, student := uuid.New(), uuid.NewString(), uuid.New()
	body := `{"student_id":"` + student.String() + `","status":"present"}`
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"điểm danh trùng", service.NewAttendanceAlreadyRecordedError(student), service.AttendanceAlreadyRecordedCode},
		{"lớp đã lưu trữ", service.ErrClassArchived, "CLASS_ARCHIVED"},
	} {
		app := fiber.New(fiber.Config{ErrorHandler: middleware.JSONErrorHandler})
		app.Use(middleware.ErrorResponseFormat())
		app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", actor); return c.Next() })
		app.Post("/sessions/:sessionId/attendances", NewScheduleHandler(&teacherScheduleSvc{err: tc.err}, nil).MarkAttendance)

		status, out := callJSON(t, app, "POST", "/sessions/"+session+"/attendances", body)
		msg, _ := out["message"].(string)
		if status != fiber.StatusConflict || out["code"] != tc.code || msg == "" {
			t.Errorf("%s: status=%d body=%v, muốn 409 %s", tc.name, status, out, tc.code)
		}
	}
	app := fiber.New()
	app.Use(middleware.ErrorResponseFormat())
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", actor); return c.Next() })
	app.Post("/sessions/:sessionId/attendances", NewScheduleHandler(&teacherScheduleSvc{err: service.NewAttendanceAlreadyRecordedError(student)}, nil).MarkAttendance)
	_, out := callJSON(t, app, "POST", "/sessions/"+session+"/attendances", body)
	if out["student_id"] != student.String() || out["error"] != "attendance already recorded for student "+student.String() {
		t.Errorf("thiếu student_id hoặc câu cũ ở error: %v", out)
	}
}
