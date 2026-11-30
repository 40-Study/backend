package router

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

// requireActiveTeacher: chỉ vai TEACHER đang hoạt động qua; học viên, phụ huynh, admin và token không có vai đều 403 NOT_TEACHER.
func TestRequireActiveTeacher(t *testing.T) {
	cases := []struct {
		role     any
		wantCode int
	}{
		{"TEACHER", 200}, {"STUDENT", 403}, {"PARENT", 403}, {"SYSTEM_ADMIN", 403}, {"", 403}, {nil, 403},
	}
	for _, tc := range cases {
		app := fiber.New()
		app.Get("/x", func(c *fiber.Ctx) error { c.Locals("active_role", tc.role); return c.Next() }, requireActiveTeacher,
			func(c *fiber.Ctx) error { return c.SendString("ok") })
		resp, err := app.Test(httptest.NewRequest("GET", "/x", nil))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != tc.wantCode {
			t.Errorf("role %v: status %d, muốn %d", tc.role, resp.StatusCode, tc.wantCode)
		}
		if tc.wantCode == 403 && !strings.Contains(string(body), NotTeacherCode) {
			t.Errorf("role %v: body %q thiếu code %s", tc.role, body, NotTeacherCode)
		}
	}
}
