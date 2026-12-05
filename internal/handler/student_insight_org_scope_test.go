package handler

// GD2 2.1–2.3: route tổ chức với organization_id sai định dạng hoặc uuid rỗng trả 400 ERR_INVALID_ID ngay ở handler, KHÔNG rơi về
// ngữ cảnh không phạm vi (sẽ thành phạm vi giảng viên của người gọi). svc nil: chạm service là panic, nên 400 chứng minh handler
// dừng trước.

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestStudentInsightHandler_OrgRouteIDKhongHopLe(t *testing.T) {
	ih := &StudentInsightHandler{}
	oh := &OrgStudentHandler{}
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Get("/organizations/:organization_id/alert-thresholds", ih.GetMyThresholds)
	app.Post("/organizations/:organization_id/student-alerts/recompute", ih.RecomputeAlerts)
	app.Get("/organizations/:organization_id/student-insights/:studentId/progress", ih.GetProgress)
	app.Get("/organizations/:organization_id/students", oh.ListStudents)

	for _, org := range []string{uuid.Nil.String(), "not-a-uuid"} {
		for _, rt := range []struct{ method, path string }{
			{"GET", "/organizations/" + org + "/alert-thresholds"},
			{"POST", "/organizations/" + org + "/student-alerts/recompute"},
			{"GET", "/organizations/" + org + "/student-insights/" + uuid.NewString() + "/progress"},
			{"GET", "/organizations/" + org + "/students"},
		} {
			resp, err := app.Test(httptest.NewRequest(rt.method, rt.path, nil), -1)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != fiber.StatusBadRequest || !strings.Contains(string(body), "ERR_INVALID_ID") {
				t.Errorf("%s %s: %d %s, muốn 400 ERR_INVALID_ID", rt.method, rt.path, resp.StatusCode, body)
			}
		}
	}
}
