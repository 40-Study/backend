package handler

// Ánh xạ HTTP của lịch dạy: quyền đọc/ghi điểm danh trả 403 kèm mã ổn định, tạo buổi từ lịch lặp trả 201 khi tạo mới và 200 khi đã có,
// đơn xin nghỉ của giảng viên chỉ chạy với người gọi đã đăng nhập. Service giả nhúng interface nil (gọi nhầm method là panic).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type teacherScheduleSvc struct {
	service.ScheduleServiceInterface
	err     error
	created bool
	gotUser uuid.UUID
}

func (s *teacherScheduleSvc) GetSessionAttendances(_ context.Context, _, actor uuid.UUID, _ bool) ([]dto.SessionAttendanceResponseDTO, error) {
	s.gotUser = actor
	return nil, s.err
}

func (s *teacherScheduleSvc) MarkAttendance(_ context.Context, _ uuid.UUID, _ dto.MarkAttendanceDTO, actor uuid.UUID, _ bool) (*dto.SessionAttendanceResponseDTO, error) {
	s.gotUser = actor
	return &dto.SessionAttendanceResponseDTO{}, s.err
}

func (s *teacherScheduleSvc) CreateSessionFromSchedule(_ context.Context, classID, actor uuid.UUID, _ bool, _ dto.CreateSessionFromScheduleDTO) (*dto.ClassSessionResponseDTO, bool, error) {
	s.gotUser = actor
	if s.err != nil {
		return nil, false, s.err
	}
	return &dto.ClassSessionResponseDTO{ID: uuid.New(), ClassID: classID}, s.created, nil
}

func scheduleTestApp(svc service.ScheduleServiceInterface, actor uuid.UUID) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", actor); return c.Next() })
	h := NewScheduleHandler(svc, nil)
	app.Get("/sessions/:sessionId/attendances", h.GetSessionAttendances)
	app.Post("/sessions/:sessionId/attendances", h.MarkAttendance)
	app.Post("/classes/:classId/sessions/from-schedule", h.CreateSessionFromSchedule)
	return app
}

func callJSON(t *testing.T, app *fiber.App, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

func TestScheduleHandler_AttendanceForbiddenCarriesStableCode(t *testing.T) {
	actor, session := uuid.New(), uuid.NewString()
	for _, tc := range []struct {
		name, method, path, body string
		err                      error
		code                     string
	}{
		{"đọc không có quyền", "GET", "/sessions/" + session + "/attendances", "", service.ErrAttendanceReadForbidden, "ATTENDANCE_READ_FORBIDDEN"},
		{"ghi khi chỉ có quyền xem", "POST", "/sessions/" + session + "/attendances",
			`{"student_id":"` + uuid.NewString() + `","status":"present"}`, service.ErrAttendanceWriteForbidden, "ATTENDANCE_WRITE_FORBIDDEN"},
	} {
		svc := &teacherScheduleSvc{err: tc.err}
		status, body := callJSON(t, scheduleTestApp(svc, actor), tc.method, tc.path, tc.body)
		if status != fiber.StatusForbidden || body["code"] != tc.code || body["message"] == "" {
			t.Errorf("%s: status=%d body=%v, muốn 403 %s", tc.name, status, body, tc.code)
		}
		if svc.gotUser != actor {
			t.Errorf("%s: service không nhận người gọi", tc.name)
		}
	}
	// Lỗi không có mã vẫn giữ cách trả cũ (không bị chuyển thành lỗi mã).
	status, body := callJSON(t, scheduleTestApp(&teacherScheduleSvc{err: errors.New("boom")}, actor), "GET", "/sessions/"+session+"/attendances", "")
	if status != fiber.StatusInternalServerError || body["code"] != nil {
		t.Errorf("lỗi lạ: status=%d body=%v", status, body)
	}
}

func TestScheduleHandler_CreateSessionFromScheduleStatusFollowsCreated(t *testing.T) {
	actor, class := uuid.New(), uuid.NewString()
	path := "/classes/" + class + "/sessions/from-schedule"
	body := `{"schedule_id":"` + uuid.NewString() + `","date":"2026-12-07"}`

	status, out := callJSON(t, scheduleTestApp(&teacherScheduleSvc{created: true}, actor), "POST", path, body)
	if status != fiber.StatusCreated || out["created"] != true || out["data"] == nil {
		t.Errorf("tạo mới: status=%d body=%v", status, out)
	}
	status, out = callJSON(t, scheduleTestApp(&teacherScheduleSvc{created: false}, actor), "POST", path, body)
	if status != fiber.StatusOK || out["created"] != false {
		t.Errorf("đã có: status=%d body=%v", status, out)
	}
	status, _ = callJSON(t, scheduleTestApp(&teacherScheduleSvc{}, actor), "POST", path, `{"date":"2026-12-07"}`)
	if status != fiber.StatusBadRequest {
		t.Errorf("thiếu schedule_id: status=%d, muốn 400", status)
	}
	status, out = callJSON(t, scheduleTestApp(&teacherScheduleSvc{err: service.ErrScheduleDateMismatch}, actor), "POST", path, body)
	if status != fiber.StatusBadRequest || out["code"] != "SCHEDULE_DATE_MISMATCH" {
		t.Errorf("sai ngày: status=%d body=%v", status, out)
	}
	status, out = callJSON(t, scheduleTestApp(&teacherScheduleSvc{err: service.ErrScheduleOccurrenceCancelled}, actor), "POST", path, body)
	if status != fiber.StatusConflict || out["code"] != "SESSION_OCCURRENCE_CANCELLED" {
		t.Errorf("buổi đã huỷ: status=%d body=%v", status, out)
	}
}

type leaveSvc struct {
	service.TeacherLeaveRequestServiceInterface
	got uuid.UUID
}

func (s *leaveSvc) List(_ context.Context, teacher uuid.UUID, _ string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error) {
	s.got = teacher
	return &dto.TeacherLeaveRequestListDTO{Items: []dto.TeacherLeaveRequestDTO{}, Page: page, PageSize: pageSize}, nil
}

func (s *leaveSvc) Create(_ context.Context, teacher uuid.UUID, _ dto.CreateTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error) {
	s.got = teacher
	return &dto.TeacherLeaveRequestDTO{Status: "pending"}, nil
}

func TestTeacherLeaveRequestHandler_UsesCallerAndValidatesBody(t *testing.T) {
	actor := uuid.New()
	svc := &leaveSvc{}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", actor); return c.Next() })
	h := NewTeacherLeaveRequestHandler(svc)
	app.Get("/me/leave-requests", h.List)
	app.Post("/me/leave-requests", h.Create)
	app.Get("/me/leave-requests/:id", h.Get)

	status, out := callJSON(t, app, "GET", "/me/leave-requests?page=2&page_size=5", "")
	data, _ := out["data"].(map[string]any)
	if status != fiber.StatusOK || svc.got != actor || data["page"] != float64(2) || data["page_size"] != float64(5) {
		t.Errorf("danh sách: status=%d body=%v got=%v", status, out, svc.got)
	}
	status, _ = callJSON(t, app, "POST", "/me/leave-requests", `{"session_id":"`+uuid.NewString()+`","reason":"Bận"}`)
	if status != fiber.StatusCreated {
		t.Errorf("tạo đơn: status=%d, muốn 201", status)
	}
	status, out = callJSON(t, app, "POST", "/me/leave-requests", `{"session_id":"not-a-uuid","reason":""}`)
	if status != fiber.StatusBadRequest || out["code"] != "ERR_VALIDATION" {
		t.Errorf("dữ liệu sai: status=%d body=%v", status, out)
	}
	status, out = callJSON(t, app, "GET", "/me/leave-requests/abc", "")
	if status != fiber.StatusBadRequest || out["code"] != "ERR_INVALID_ID" {
		t.Errorf("id sai: status=%d body=%v", status, out)
	}

	anon := fiber.New()
	anon.Get("/me/leave-requests", NewTeacherLeaveRequestHandler(svc).List)
	if status, _ := callJSON(t, anon, "GET", "/me/leave-requests", ""); status != fiber.StatusUnauthorized {
		t.Errorf("chưa đăng nhập: status=%d, muốn 401", status)
	}
}
