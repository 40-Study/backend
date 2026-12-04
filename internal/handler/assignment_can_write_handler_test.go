package handler

// GET /assignments/:id trả thêm can_write = người gọi qua AuthorizeEdit (quyền sửa bài); lỗi quyền -> false, vẫn 200.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
)

type canWriteEditAuth struct{ err error }

func (f canWriteEditAuth) AuthorizeEdit(context.Context, uuid.UUID, uuid.UUID, bool) error { return f.err }

func TestAssignmentHandler_GetByID_CanWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"sửa được", nil, true},
		{"không có quyền sửa", apperr.ForbiddenCode("ERR_FORBIDDEN", "x"), false},
		{"khoá phí sàn", apperr.ForbiddenCode("PLATFORM_FEE_EXPIRED", "x"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
			h := NewAssignmentHandler(&s2AssignmentSvc{}, nil, nil)
			h.SetEditAuthorizer(canWriteEditAuth{err: tc.err})
			app.Get("/assignments/:id", h.GetByID)
			id := uuid.NewString()
			res, err := app.Test(httptest.NewRequest("GET", "/assignments/"+id, nil), -1)
			if err != nil || res.StatusCode != fiber.StatusOK {
				t.Fatalf("status=%v err=%v", res, err)
			}
			var body struct {
				Data map[string]any `json:"data"`
			}
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if body.Data["can_write"] != tc.want || body.Data["id"] != id {
				t.Fatalf("data=%v, muốn can_write=%v", body.Data, tc.want)
			}
		})
	}
}
