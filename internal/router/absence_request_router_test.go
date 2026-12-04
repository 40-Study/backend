package router

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

// requireActiveStudent: chỉ vai học sinh đang hoạt động (STUDENT, ORG_STUDENT) qua; phụ huynh, giảng viên, admin và token
// không có vai đều 403 NOT_STUDENT (route /student/absence-requests).
func TestRequireActiveStudent(t *testing.T) {
	cases := []struct {
		role     any
		wantCode int
	}{
		{"STUDENT", 200}, {"ORG_STUDENT", 200}, {"PARENT", 403}, {"TEACHER", 403}, {"SYSTEM_ADMIN", 403}, {"", 403}, {nil, 403},
	}
	for _, tc := range cases {
		app := fiber.New()
		app.Get("/x", func(c *fiber.Ctx) error { c.Locals("active_role", tc.role); return c.Next() }, requireActiveStudent,
			func(c *fiber.Ctx) error { return c.SendString("ok") })
		resp, err := app.Test(httptest.NewRequest("GET", "/x", nil))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != tc.wantCode {
			t.Errorf("role %v: status %d, muốn %d", tc.role, resp.StatusCode, tc.wantCode)
		}
		if tc.wantCode == 403 && !strings.Contains(string(body), NotStudentCode) {
			t.Errorf("role %v: body %q thiếu code %s", tc.role, body, NotStudentCode)
		}
	}
}
