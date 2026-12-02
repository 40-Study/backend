package handler

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// Không phải thành viên phòng live: 403 với mã ổn định, không phải 500 ERR_INTERNAL.
func TestStudyHandler_NotSessionMemberIsForbiddenWithCode(t *testing.T) {
	access := func(context.Context, service.StudyScope, uuid.UUID, bool, bool) (bool, error) {
		return false, service.ErrNotSessionMember
	}
	h := NewStudyAssistHandler(&service.StudyAssistService{}, access, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Post("/status", h.Status)
	req := httptest.NewRequest("POST", "/status", strings.NewReader(`{"session_id":"`+uuid.NewString()+`"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil || res.StatusCode != 403 {
		t.Fatalf("want 403, got %v %v", res, err)
	}
	var body struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(res.Body).Decode(&body)
	if body.Code != "NOT_SESSION_MEMBER" {
		t.Fatalf("want code NOT_SESSION_MEMBER, got %q", body.Code)
	}
}
