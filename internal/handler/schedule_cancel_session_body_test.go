package handler

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// Huỷ buổi không nhập lý do: web gửi DELETE không body và không Content-Type; trước đây BodyParser trả lỗi nên nút
// "Huỷ buổi" luôn báo 400. Lý do (nếu có) vẫn phải là JSON hợp lệ.
func TestCancelSession_ReasonBodyIsOptional(t *testing.T) {
	actor := uuid.New()
	path := "/classes/" + uuid.NewString() + "/sessions/" + uuid.NewString()
	for _, tc := range []struct {
		name, body, ctype string
		want              int
		called            bool
	}{
		{"không body, không Content-Type", "", "", fiber.StatusOK, true},
		{"có lý do", `{"cancel_reason":"ốm"}`, "application/json", fiber.StatusOK, true},
		{"body hỏng", `{"cancel_reason":`, "application/json", fiber.StatusBadRequest, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &s5ScheduleSvc{}
			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", actor); return c.Next() })
			app.Delete("/classes/:classId/sessions/:id", NewScheduleHandler(svc, nil).CancelSession)
			req := httptest.NewRequest("DELETE", path, strings.NewReader(tc.body))
			if tc.ctype != "" {
				req.Header.Set("Content-Type", tc.ctype)
			}
			res, err := app.Test(req, -1)
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != tc.want || (svc.gotActor == actor) != tc.called {
				t.Fatalf("status=%d (muốn %d), service gọi=%v (muốn %v)", res.StatusCode, tc.want, svc.gotActor == actor, tc.called)
			}
		})
	}
}
