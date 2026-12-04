package handler

// Nhóm sửa bài /assignments/:id theo luật ghi của quản lý bài tập (PO 04/12: chủ tổ chức sửa được mọi thứ trong tổ chức):
// khi có editAuth, mọi route sửa (PUT, DELETE, publish, unpublish, test case POST/import/PUT/DELETE) đi qua AuthorizeEdit và
// trả đúng mã lỗi của nó; PUT bài và PUT test case chạy validator (400 ERR_VALIDATION kèm errors).

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

func (s *s3AssignmentSvc) UpdateTestCase(context.Context, uuid.UUID, uuid.UUID, dto.UpdateTestCaseDTO) (*model.TestCase, error) {
	s.mutated = true
	return &model.TestCase{}, nil
}

type fakeEditAuth struct {
	err   error
	calls int
}

func (a *fakeEditAuth) AuthorizeEdit(context.Context, uuid.UUID, uuid.UUID, bool) error {
	a.calls++
	return a.err
}

func editAuthApp(svc *s3AssignmentSvc, auth *fakeEditAuth) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	h := NewAssignmentHandler(svc, nil, nil)
	h.SetEditAuthorizer(auth)
	app.Put("/assignments/:id", h.Update)
	app.Delete("/assignments/:id", h.Delete)
	app.Post("/assignments/:id/publish", h.Publish)
	app.Post("/assignments/:id/unpublish", h.Unpublish)
	app.Get("/assignments/:id/testcases", h.GetTestCases)
	app.Post("/assignments/:id/testcases", h.AddTestCase)
	app.Post("/assignments/:id/testcases/import", h.ImportTestCases)
	app.Put("/assignments/:id/testcases/:tcId", h.UpdateTestCase)
	app.Delete("/assignments/:id/testcases/:tcId", h.DeleteTestCase)
	return app
}

func editDo(t *testing.T, app *fiber.App, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func TestAssignmentEditAuthz_AllEditRoutesUseAuthorizeEdit(t *testing.T) {
	id := uuid.NewString()
	writes := []struct{ method, path, body string }{
		{"PUT", "/assignments/" + id, `{"title":"Bài mới"}`},
		{"DELETE", "/assignments/" + id, `{}`},
		{"POST", "/assignments/" + id + "/publish", `{}`},
		{"POST", "/assignments/" + id + "/unpublish", `{}`},
		{"POST", "/assignments/" + id + "/testcases", `{"input":"1","expected_output":"1"}`},
		{"POST", "/assignments/" + id + "/testcases/import", `{"test_cases":[{"input":"1","expected_output":"1"}]}`},
		{"PUT", "/assignments/" + id + "/testcases/" + uuid.NewString(), `{"expected_output":"2"}`},
		{"DELETE", "/assignments/" + id + "/testcases/" + uuid.NewString(), `{}`},
	}
	denials := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"người ngoài / tổ chức khác", apperr.NotFound("Không tìm thấy bài tập."), 404, "ERR_NOT_FOUND"},
		{"học viên", apperr.ForbiddenCode("ERR_FORBIDDEN", "Bạn không có quyền quản lý bài tập này."), 403, "ERR_FORBIDDEN"},
		{"chủ tổ chức, đối tác hết hạn", service.ErrPartnerFeeExpiredManage, 403, "PLATFORM_FEE_EXPIRED"},
	}
	for _, w := range writes {
		for _, d := range denials {
			// canManage=true ở service giả: chứng minh handler KHÔNG còn dựa vào CanManage khi có editAuth.
			svc := &s3AssignmentSvc{canManage: true}
			auth := &fakeEditAuth{err: d.err}
			status, body := editDo(t, editAuthApp(svc, auth), w.method, w.path, w.body)
			if status != d.status || body["code"] != d.code || svc.mutated || auth.calls != 1 {
				t.Errorf("%s %s (%s): status=%d body=%v mutated=%v calls=%d", w.method, w.path, d.name, status, body, svc.mutated, auth.calls)
			}
		}
		// Được phép (vd chủ tổ chức của lớp): service bị ghi dù CanManage=false.
		svc := &s3AssignmentSvc{}
		status, body := editDo(t, editAuthApp(svc, &fakeEditAuth{}), w.method, w.path, w.body)
		if status >= 300 || !svc.mutated {
			t.Errorf("%s %s được phép: status=%d body=%v mutated=%v", w.method, w.path, status, body, svc.mutated)
		}
	}
}

func TestAssignmentEditAuthz_HiddenTestsForEditors(t *testing.T) {
	id := uuid.NewString()
	svc := &s3AssignmentSvc{canView: true}
	var gotHidden bool
	svcHidden := &hiddenSpySvc{s3AssignmentSvc: svc, got: &gotHidden}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	h := NewAssignmentHandler(svcHidden, nil, nil)
	h.SetEditAuthorizer(&fakeEditAuth{})
	app.Get("/assignments/:id/testcases", h.GetTestCases)
	if status, _ := editDo(t, app, "GET", "/assignments/"+id+"/testcases?include_hidden=true", ""); status != 200 || !gotHidden {
		t.Fatalf("người sửa được bài (chủ tổ chức) phải thấy test ẩn: status=%d hidden=%v", status, gotHidden)
	}
	h.SetEditAuthorizer(&fakeEditAuth{err: apperr.ForbiddenCode("ERR_FORBIDDEN", "x")})
	if status, _ := editDo(t, app, "GET", "/assignments/"+id+"/testcases?include_hidden=true", ""); status != 200 || gotHidden {
		t.Fatalf("học viên không được thấy test ẩn: status=%d hidden=%v", status, gotHidden)
	}
}

type hiddenSpySvc struct {
	*s3AssignmentSvc
	got *bool
}

func (s *hiddenSpySvc) GetTestCases(_ context.Context, _ uuid.UUID, includeHidden bool) ([]model.TestCase, error) {
	*s.got = includeHidden
	return nil, nil
}

func TestAssignmentEditAuthz_Validation(t *testing.T) {
	id := uuid.NewString()
	cases := []struct {
		method, path, body, field string
	}{
		{"PUT", "/assignments/" + id, `{"title":"ab"}`, "title"},
		{"PUT", "/assignments/" + id, `{"difficulty":"extreme"}`, "difficulty"},
		{"PUT", "/assignments/" + id, `{"language":[]}`, "language"},
		{"PUT", "/assignments/" + id + "/testcases/" + uuid.NewString(), `{"input":""}`, "input"},
		{"PUT", "/assignments/" + id + "/testcases/" + uuid.NewString(), `{"expected_output":""}`, "expected_output"},
		{"PUT", "/assignments/" + id + "/testcases/" + uuid.NewString(), `{"display_order":-1}`, "display_order"},
		{"POST", "/assignments/" + id + "/testcases", `{"input":"","expected_output":"1"}`, "input"},
		{"POST", "/assignments/" + id + "/testcases", `{"input":"1"}`, "expected_output"},
		{"POST", "/assignments/" + id + "/testcases/import", `{"test_cases":[]}`, "test_cases"},
	}
	for _, c := range cases {
		svc := &s3AssignmentSvc{}
		status, body := editDo(t, editAuthApp(svc, &fakeEditAuth{}), c.method, c.path, c.body)
		errs, _ := body["errors"].([]any)
		var field any
		if len(errs) > 0 {
			field = errs[0].(map[string]any)["field"]
		}
		if status != 400 || body["code"] != "ERR_VALIDATION" || svc.mutated || !strings.EqualFold(toString(field), c.field) {
			t.Errorf("%s %s %s: status=%d body=%v mutated=%v", c.method, c.path, c.body, status, body, svc.mutated)
		}
	}
	// Không gửi gì (mọi trường nil) vẫn hợp lệ.
	svc := &s3AssignmentSvc{}
	if status, body := editDo(t, editAuthApp(svc, &fakeEditAuth{}), "PUT", "/assignments/"+id+"/testcases/"+uuid.NewString(), `{"is_hidden":true}`); status != 200 || !svc.mutated {
		t.Errorf("chỉ đổi is_hidden: status=%d body=%v", status, body)
	}
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}
