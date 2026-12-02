package handler

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

func TestStudyHandlerAuthorizesBeforeGenerationAndTranscription(t *testing.T) {
	user := uuid.New()
	calls := 0
	access := func(_ context.Context, _ service.StudyScope, _ uuid.UUID, _ bool, generate bool) (bool, error) {
		calls++
		if !generate {
			t.Error("wrong operation passed to access check")
		}
		return false, apperr.Forbidden("Không có quyền truy cập.")
	}
	h := NewStudyAssistHandler(nil, access, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", user); return c.Next() })
	app.Post("/generate", h.Generate)
	req := httptest.NewRequest("POST", "/generate", strings.NewReader(`{"session_id":"`+uuid.NewString()+`","count":3}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil || res.StatusCode != 403 || calls != 1 {
		t.Fatalf("authorization: %v %v calls=%d", res, err, calls)
	}
}
func TestStudyHandlerRejectsAmbiguousScopeBeforeAccess(t *testing.T) {
	h := NewStudyAssistHandler(nil, func(context.Context, service.StudyScope, uuid.UUID, bool, bool) (bool, error) {
		t.Fatal("access called for invalid scope")
		return false, nil
	}, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() })
	app.Post("/report", h.Report)
	req := httptest.NewRequest("POST", "/report", strings.NewReader(`{"lesson_id":"`+uuid.NewString()+`","session_id":"`+uuid.NewString()+`"}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil || res.StatusCode != 400 {
		t.Fatalf("scope: %v %v", res, err)
	}
}
