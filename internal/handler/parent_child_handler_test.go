package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/service"
)

// fakeParentChildSvc ghi lại tham số đã nhận; err != nil thì mọi hàm trả lỗi đó.
type fakeParentChildSvc struct {
	service.ParentChildServiceInterface
	err                      error
	calls                    int
	gotStatus, gotPeriod     string
	gotLimit, gotPage, gotPS int
	gotStatuses              []string
}

func (f *fakeParentChildSvc) ListChildClasses(_ context.Context, _, _ uuid.UUID, page, pageSize int) (*dto.ParentChildClassesResponseDto, error) {
	f.calls++
	f.gotPage, f.gotPS = page, pageSize
	return &dto.ParentChildClassesResponseDto{Items: []dto.ParentChildClassItemDto{}}, f.err
}

func (f *fakeParentChildSvc) GetChildClass(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*dto.ParentChildClassDetailDto, error) {
	f.calls++
	return &dto.ParentChildClassDetailDto{}, f.err
}

func (f *fakeParentChildSvc) GetChildAssignment(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*dto.ParentChildAssignmentDetailDto, error) {
	f.calls++
	return &dto.ParentChildAssignmentDetailDto{}, f.err
}

func (f *fakeParentChildSvc) GetChildInsights(_ context.Context, _, _ uuid.UUID, period string) (*dto.ParentChildInsightsDto, error) {
	f.calls++
	f.gotPeriod = period
	return &dto.ParentChildInsightsDto{}, f.err
}

func (f *fakeParentChildSvc) GetRecommendedCourses(_ context.Context, _, _ uuid.UUID, limit int) (*dto.RecommendedCoursesResponseDto, error) {
	f.calls++
	f.gotLimit = limit
	return &dto.RecommendedCoursesResponseDto{}, f.err
}

func (f *fakeParentChildSvc) ListChildLiveSessions(_ context.Context, _, _ uuid.UUID, statuses []string, page, pageSize int) (*dto.ParentChildLiveSessionsResponseDto, error) {
	f.calls++
	f.gotStatuses = statuses
	f.gotPage, f.gotPS = page, pageSize
	return &dto.ParentChildLiveSessionsResponseDto{Data: []dto.ParentChildLiveSessionDto{}, Page: page, PageSize: pageSize}, f.err
}

func parentChildApp(svc *fakeParentChildSvc) *fiber.App {
	h := handler.NewParentDashboardHandler(nil).WithChildService(svc)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	g := app.Group("/parent/children/:id")
	g.Get("/assignments/:assignmentId", h.GetChildAssignment)
	g.Get("/classes", h.GetChildClasses)
	g.Get("/classes/:classId", h.GetChildClass)
	g.Get("/insights", h.GetChildInsights)
	g.Get("/recommended-courses", h.GetChildRecommendedCourses)
	g.Get("/live-sessions", h.GetChildLiveSessions)
	return app
}

func getParentChildJSON(t *testing.T, app *fiber.App, path string) (int, map[string]interface{}) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", path, nil))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	body := map[string]interface{}{}
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body
}

func TestParentChildHandler_EnvelopeAndParams(t *testing.T) {
	svc := &fakeParentChildSvc{}
	app := parentChildApp(svc)
	child := uuid.NewString()
	for _, path := range []string{
		"/parent/children/" + child + "/classes?page=2&page_size=5",
		"/parent/children/" + child + "/classes/" + uuid.NewString(),
		"/parent/children/" + child + "/assignments/" + uuid.NewString(),
		"/parent/children/" + child + "/insights?period=month",
		"/parent/children/" + child + "/recommended-courses?limit=7",
	} {
		code, body := getParentChildJSON(t, app, path)
		if code != 200 || body["message"] != "success" || body["data"] == nil {
			t.Errorf("%s: %d %v", path, code, body)
		}
	}
	if svc.gotPage != 2 || svc.gotPS != 5 || svc.gotPeriod != "month" || svc.gotLimit != 7 {
		t.Errorf("tham số không tới service: %+v", svc)
	}
}

func TestParentChildHandler_BadIDs(t *testing.T) {
	svc := &fakeParentChildSvc{}
	app := parentChildApp(svc)
	if code, body := getParentChildJSON(t, app, "/parent/children/khong-phai-uuid/classes"); code != 400 || body["code"] != "ERR_INVALID_ID" {
		t.Errorf("id con sai: %d %v", code, body)
	}
	child := uuid.NewString()
	for _, path := range []string{"/parent/children/" + child + "/classes/abc", "/parent/children/" + child + "/assignments/abc"} {
		if code, body := getParentChildJSON(t, app, path); code != 404 || body["code"] != "ERR_NOT_FOUND" {
			t.Errorf("%s: %d %v", path, code, body)
		}
	}
	if svc.calls != 0 {
		t.Errorf("id sai không được gọi service (%d lần)", svc.calls)
	}
}

func TestParentChildHandler_ServiceErrorsPassThrough(t *testing.T) {
	child := uuid.NewString()
	cases := []struct {
		err  error
		code int
	}{
		{&apperr.KnownError{Status: 403, Code: "ERR_CHILD_NOT_LINKED", Message: "x"}, 403},
		{apperr.NotFound("x"), 404},
		{apperr.BadRequestCode("ERR_INVALID_PERIOD", "x"), 400},
		{io.ErrUnexpectedEOF, 500},
	}
	for _, tc := range cases {
		app := parentChildApp(&fakeParentChildSvc{err: tc.err})
		if code, _ := getParentChildJSON(t, app, "/parent/children/"+child+"/insights?period=year"); code != tc.code {
			t.Errorf("lỗi %v: HTTP %d, muốn %d", tc.err, code, tc.code)
		}
	}
}

func TestParentChildHandler_LiveSessionsEnvelopeAndParams(t *testing.T) {
	svc := &fakeParentChildSvc{}
	app := parentChildApp(svc)
	code, body := getParentChildJSON(t, app, "/parent/children/"+uuid.NewString()+"/live-sessions?status=ended,live&page=3&page_size=10")
	if code != 200 {
		t.Fatalf("%d %v", code, body)
	}
	// Envelope như GET /livestream: {data, total, page, page_size}, không bọc message.
	if _, wrapped := body["message"]; wrapped || body["data"] == nil || body["total"] == nil || body["page"] != float64(3) || body["page_size"] != float64(10) {
		t.Fatalf("envelope sai: %v", body)
	}
	if svc.gotPage != 3 || svc.gotPS != 10 || len(svc.gotStatuses) != 2 || svc.gotStatuses[0] != "ended" || svc.gotStatuses[1] != "live" {
		t.Fatalf("tham số không tới service: %+v", svc)
	}
	if code, body := getParentChildJSON(t, app, "/parent/children/khong-phai-uuid/live-sessions"); code != 400 || body["code"] != "ERR_INVALID_ID" {
		t.Fatalf("id con sai: %d %v", code, body)
	}
}
