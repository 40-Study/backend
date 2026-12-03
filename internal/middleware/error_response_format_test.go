package middleware

import (
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	fiberrecover "github.com/gofiber/fiber/v2/middleware/recover"
)

// newErrorFormatApp: app có cùng thứ tự middleware như app thật (định dạng lỗi -> recover -> route).
func newErrorFormatApp(routes func(app *fiber.App)) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: JSONErrorHandler})
	app.Use(ErrorResponseFormat())
	app.Use(fiberrecover.New())
	routes(app)
	return app
}

func callJSON(t *testing.T, app *fiber.App, method, path string) (int, map[string]any, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, path, nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body không phải JSON: %q", raw)
	}
	return resp.StatusCode, body, string(raw)
}

// Chuỗi lỗi nội bộ mà handler cũ đưa vào body qua err.Error(): không chuỗi nào được tới client.
func TestErrorResponseFormat_NeverLeaksInternalErrorText(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   fiber.Map
		leak   string
	}{
		{"validator", 400, fiber.Map{"message": "Failed to create exercise", "error": "Key: 'CreateExerciseDTO.MemoryLimit' Error:Field validation for 'MemoryLimit' failed on the 'max' tag"}, "CreateExerciseDTO"},
		{"postgres unique", 409, fiber.Map{"message": "Failed", "error": `ERROR: duplicate key value violates unique constraint "uni_users_email" (SQLSTATE 23505)`}, "uni_users_email"},
		{"gorm not found", 404, fiber.Map{"error": "record not found"}, "record not found"},
		{"uuid parse", 400, fiber.Map{"message": "Invalid class ID", "error": "invalid UUID length: 14"}, "invalid UUID"},
		{"json decode", 400, fiber.Map{"message": "Invalid request body", "error": "invalid character 'x' looking for beginning of value"}, "invalid character"},
		{"wrapped db", 400, fiber.Map{"message": "x", "error": "check existing attendance: dial tcp 10.0.0.5:5432: connect: connection refused"}, "10.0.0.5"},
		{"500 english", 500, fiber.Map{"error": "failed to load class roster"}, "failed to load"},
		{"leak in message", 400, fiber.Map{"message": "pq: relation \"classes\" does not exist"}, "relation"},
		{"context", 504, fiber.Map{"message": "context deadline exceeded"}, "context deadline"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newErrorFormatApp(func(app *fiber.App) {
				app.Get("/x", func(c *fiber.Ctx) error { return c.Status(tc.status).JSON(tc.body) })
			})
			status, body, raw := callJSON(t, app, "GET", "/x")
			if status != tc.status {
				t.Fatalf("status %d, muốn %d", status, tc.status)
			}
			if strings.Contains(raw, tc.leak) {
				t.Fatalf("body còn lộ %q: %s", tc.leak, raw)
			}
			code, _ := body["code"].(string)
			msg, _ := body["message"].(string)
			if code == "" || !hasVietnamese(msg) {
				t.Fatalf("thiếu code hoặc message tiếng Việt: %s", raw)
			}
		})
	}
}

// Mã trần (không có câu đọc được) phải có message tiếng Việt và `code`.
func TestErrorResponseFormat_BareCodeGetsMessage(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/live", func(c *fiber.Ctx) error {
			return c.Status(409).JSON(fiber.Map{"message": "LIVESTREAM_STATE_CONFLICT", "error": "livestream is not live"})
		})
		app.Get("/lesson", func(c *fiber.Ctx) error {
			return c.Status(403).JSON(fiber.Map{"message": "Forbidden", "error": "LESSON_LOCKED"})
		})
		app.Get("/coded", func(c *fiber.Ctx) error {
			return c.Status(409).JSON(fiber.Map{"code": "LIVESTREAM_STATE_CONFLICT", "message": "livestream is not live", "error": "LIVESTREAM_STATE_CONFLICT"})
		})
	})
	// Mã LIVESTREAM_* trần giữ nguyên ở `message`: phòng live web/mobile đọc mã ở đó (MeetApiError.code = body.message).
	_, body, raw := callJSON(t, app, "GET", "/live")
	if body["code"] != "LIVESTREAM_STATE_CONFLICT" || body["message"] != "LIVESTREAM_STATE_CONFLICT" {
		t.Fatalf("/live: %s", raw)
	}
	if body["error"] != "livestream is not live" {
		t.Fatalf("/live phải giữ `error` cho client cũ: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/lesson")
	if body["code"] != "LESSON_LOCKED" || body["message"] != codeMessages["LESSON_LOCKED"] || body["error"] != "LESSON_LOCKED" {
		t.Fatalf("/lesson: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/coded")
	if body["code"] != "LIVESTREAM_STATE_CONFLICT" || body["message"] != codeMessages["LIVESTREAM_STATE_CONFLICT"] {
		t.Fatalf("/coded: %s", raw)
	}
}

// Tương thích ngược: không đổi code có sẵn, không đổi câu tiếng Việt có sẵn, câu nghiệp vụ tiếng Anh còn ở `error`, 403 mã trần
// của phòng live giữ `message` (client đọc mã ở đó).
func TestErrorResponseFormat_BackwardCompatible(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/vi", func(c *fiber.Ctx) error {
			return c.Status(409).JSON(fiber.Map{"code": "CLASS_FULL", "message": "Lớp đã đủ chỗ.", "class_id": "c1"})
		})
		app.Get("/en", func(c *fiber.Ctx) error {
			return c.Status(409).JSON(fiber.Map{"message": "course already in cart"})
		})
		app.Get("/kicked", func(c *fiber.Ctx) error {
			return c.Status(403).JSON(fiber.Map{"message": "KICKED", "error": "you were removed from this session"})
		})
		app.Get("/ok", func(c *fiber.Ctx) error { return c.JSON(fiber.Map{"message": "OK", "error": "json: x"}) })
		app.Get("/run", func(c *fiber.Ctx) error {
			return c.Status(400).JSON(fiber.Map{"stderr": "", "error": "panic: runtime error: index out of range"})
		})
	})
	_, body, raw := callJSON(t, app, "GET", "/vi")
	if body["code"] != "CLASS_FULL" || body["message"] != "Lớp đã đủ chỗ." || body["class_id"] != "c1" || body["error"] != nil {
		t.Fatalf("/vi bị đổi: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/en")
	if body["code"] != "ERR_CONFLICT" || !hasVietnamese(body["message"].(string)) || body["error"] != "course already in cart" {
		t.Fatalf("/en: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/kicked")
	if body["code"] != "KICKED" || body["message"] != "KICKED" || body["error"] != "you were removed from this session" {
		t.Fatalf("/kicked: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/ok")
	if body["error"] != "json: x" || body["code"] != nil {
		t.Fatalf("2xx không được đụng tới: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/run")
	if body["error"] != "panic: runtime error: index out of range" {
		t.Fatalf("output chạy code ở `error` phải giữ nguyên: %s", raw)
	}
}

// Body validate cũ {message: "Validation failed", errors: [...]} -> ERR_VALIDATION, message là lỗi trường đầu tiên; lỗi sai
// kiểu JSON của một trường -> errors[] nêu tên JSON của trường.
func TestErrorResponseFormat_ValidationErrors(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/v", func(c *fiber.Ctx) error {
			return c.Status(400).JSON(fiber.Map{"message": "Validation failed", "errors": []fiber.Map{
				{"field": "memory_limit", "tag": "max", "message": "Giới hạn bộ nhớ phải nhỏ hơn hoặc bằng 1500."},
			}})
		})
		app.Get("/type", func(c *fiber.Ctx) error {
			return c.Status(400).JSON(fiber.Map{"message": "Invalid request body",
				"error": "json: cannot unmarshal string into Go struct field CreateExerciseDTO.memory_limit of type int"})
		})
	})
	_, body, raw := callJSON(t, app, "GET", "/v")
	if body["code"] != ValidationErrorCode || body["message"] != "Giới hạn bộ nhớ phải nhỏ hơn hoặc bằng 1500." || body["error"] != nil {
		t.Fatalf("/v: %s", raw)
	}
	_, body, raw = callJSON(t, app, "GET", "/type")
	errs, _ := body["errors"].([]any)
	if body["code"] != ValidationErrorCode || len(errs) != 1 || strings.Contains(raw, "CreateExerciseDTO") {
		t.Fatalf("/type: %s", raw)
	}
	first := errs[0].(map[string]any)
	if first["field"] != "memory_limit" || first["message"] != "Giới hạn bộ nhớ phải là số hợp lệ." || body["message"] != first["message"] {
		t.Fatalf("/type: %s", raw)
	}
}

// Lỗi Go trả về từ handler, panic và route không tồn tại đều ra JSON {code, message}, không phải text thuần của Fiber.
func TestJSONErrorHandler_GoErrorsPanicsAndUnknownRoutes(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/err", func(c *fiber.Ctx) error { return errors.New("sql: database is closed") })
		app.Get("/fiber", func(c *fiber.Ctx) error { return fiber.NewError(400, "validation failed") })
		app.Get("/panic", func(c *fiber.Ctx) error {
			var m map[string]int
			m["x"] = 1 // panic: assignment to entry in nil map
			return nil
		})
	})
	for path, want := range map[string]struct {
		status int
		code   string
	}{
		"/err":     {500, "ERR_INTERNAL"},
		"/fiber":   {400, "ERR_INVALID_REQUEST"},
		"/panic":   {500, "ERR_INTERNAL"},
		"/missing": {404, "ERR_NOT_FOUND"},
	} {
		status, body, raw := callJSON(t, app, "GET", path)
		if status != want.status || body["code"] != want.code || !hasVietnamese(body["message"].(string)) {
			t.Errorf("%s: status %d body %s, muốn %d %s", path, status, raw, want.status, want.code)
		}
		for _, leak := range []string{"sql:", "nil map", "Cannot GET"} {
			if strings.Contains(raw, leak) {
				t.Errorf("%s lộ %q: %s", path, leak, raw)
			}
		}
	}
}
