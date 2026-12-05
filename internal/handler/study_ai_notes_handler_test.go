package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

type stubAINotes struct {
	enabled bool
	err     error
	room    string
	actor   uuid.UUID
	setTo   *bool
}

func (s *stubAINotes) SetAINotes(_ context.Context, actor uuid.UUID, _ bool, room string, enabled bool) (bool, error) {
	s.actor, s.room, s.setTo = actor, room, &enabled
	return enabled, s.err
}

func (s *stubAINotes) GetAINotes(_ context.Context, actor uuid.UUID, _ bool, room string) (bool, error) {
	s.actor, s.room = actor, room
	return s.enabled, s.err
}

func aiNotesApp(stub *stubAINotes, user uuid.UUID) *fiber.App {
	h := NewStudyAINotesHandler(stub, nil)
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		if user != uuid.Nil {
			c.Locals("user_id", user)
		}
		return c.Next()
	})
	app.Get("/api/study-assist/rooms/:roomName/ai-notes", h.Get)
	app.Post("/api/study-assist/rooms/:roomName/ai-notes", h.Set)
	return app
}

func doAINotes(t *testing.T, app *fiber.App, method, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/study-assist/rooms/room-42/ai-notes", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func TestStudyAINotesHandler_SetAndGetShapes(t *testing.T) {
	user := uuid.New()
	stub := &stubAINotes{}
	app := aiNotesApp(stub, user)
	if code, out := doAINotes(t, app, "POST", `{"enabled":true}`); code != 200 || out["enabled"] != true || stub.room != "room-42" || stub.actor != user || *stub.setTo != true {
		t.Fatalf("set: %d %v %+v", code, out, stub)
	}
	stub.enabled = true
	if code, out := doAINotes(t, app, "GET", ""); code != 200 || out["enabled"] != true {
		t.Fatalf("get: %d %v", code, out)
	}
	stub.enabled = false
	if code, out := doAINotes(t, app, "GET", ""); code != 200 || out["enabled"] != false {
		t.Fatalf("get off: %d %v", code, out)
	}
}

func TestStudyAINotesHandler_RejectsBadInputAndMapsServiceErrors(t *testing.T) {
	stub := &stubAINotes{}
	app := aiNotesApp(stub, uuid.New())
	for name, body := range map[string]string{"missing enabled": `{}`, "not json": `x`, "wrong type": `{"enabled":"yes"}`} {
		if code, _ := doAINotes(t, app, "POST", body); code != 400 || stub.setTo != nil {
			t.Fatalf("%s: code %d, service called=%v", name, code, stub.setTo != nil)
		}
	}
	for want, err := range map[int]error{403: service.ErrNotClassTeacher, 404: service.ErrSessionNotFound, 409: service.ErrLivestreamStateConflict} {
		stub.err = err
		if code, _ := doAINotes(t, app, "POST", `{"enabled":false}`); code != want {
			t.Fatalf("%v: POST code %d want %d", err, code, want)
		}
		if code, _ := doAINotes(t, app, "GET", ""); code != want {
			t.Fatalf("%v: GET code %d want %d", err, code, want)
		}
	}
	anon := aiNotesApp(&stubAINotes{}, uuid.Nil)
	if code, _ := doAINotes(t, anon, "POST", `{"enabled":true}`); code != 401 {
		t.Fatalf("anonymous: %d", code)
	}
}
