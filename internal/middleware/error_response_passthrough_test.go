package middleware

// Các body lỗi middleware định dạng lỗi phải để nguyên hoặc chỉ bổ sung, không ghi đè câu cụ thể của handler.

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func rawCall(t *testing.T, app *fiber.App, method, path string) (int, string) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(method, path, nil))
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

// 429 của bộ giới hạn tần suất không có `code`: giữ nguyên để client hiện "thử lại sau N giây" theo retry_after.
// 429 nghiệp vụ có `code` vẫn được chuẩn hoá như mọi lỗi khác.
func TestErrorResponseFormat_RateLimit429WithoutCodeUntouched(t *testing.T) {
	limiterBody := `{"error":"Too many requests, please try again later.","retry_after":37}`
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/limited", func(c *fiber.Ctx) error {
			c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			return c.Status(429).SendString(limiterBody)
		})
		app.Get("/business", func(c *fiber.Ctx) error {
			return c.Status(429).JSON(fiber.Map{"code": "FRIEND_DAILY_LIMIT_REACHED", "message": "Bạn đã gửi quá nhiều lời mời trong 24 giờ qua"})
		})
	})
	if status, raw := rawCall(t, app, "GET", "/limited"); status != 429 || raw != limiterBody {
		t.Fatalf("/limited: %d %s, muốn body giữ nguyên %s", status, raw, limiterBody)
	}
	_, body, raw := callJSON(t, app, "GET", "/business")
	if body["code"] != "FRIEND_DAILY_LIMIT_REACHED" || body["message"] != "Bạn đã gửi quá nhiều lời mời trong 24 giờ qua" {
		t.Fatalf("/business: %s", raw)
	}
}

// Đăng nhập sai quá ngưỡng: 429 của AccountFailureLockout đi qua middleware định dạng lỗi vẫn giữ câu khoá và số giây chờ.
func TestErrorResponseFormat_LoginLockout429KeepsRetryAfter(t *testing.T) {
	lockMsg := "Tài khoản tạm khoá, vui lòng thử lại sau."
	app, _ := newAccountLockoutTestApp(t, AccountLockoutConfig{KeyPrefix: "t:fmt429", MaxFailures: 2, LockoutDuration: 90 * time.Second, Message: lockMsg}, false)
	wrapped := newErrorFormatApp(func(outer *fiber.App) { outer.Mount("/", app) })
	for i := 0; i < 2; i++ {
		postLogin(t, wrapped, "victim@demo.com", "wrong-password", "")
	}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(`{"email":"victim@demo.com","password":"wrong-password"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := wrapped.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 429 {
		t.Fatalf("status %d, muốn 429: %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"error":"`+lockMsg+`"`) || !strings.Contains(string(raw), `"retry_after":`) {
		t.Fatalf("429 khoá đăng nhập mất câu hoặc retry_after: %s", raw)
	}
	if strings.Contains(string(raw), `"code"`) || strings.Contains(string(raw), "ít phút") {
		t.Fatalf("429 khoá đăng nhập bị thêm code/câu chung: %s", raw)
	}
}

// Không phải body lỗi JSON dạng object: để nguyên.
func TestErrorResponseFormat_SkipsNonErrorAndNonObjectBodies(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/ok", func(c *fiber.Ctx) error {
			return c.Status(200).JSON(fiber.Map{"message": "sql: database is closed"})
		})
		app.Get("/text", func(c *fiber.Ctx) error { return c.Status(404).SendString("record not found") })
		app.Get("/array", func(c *fiber.Ctx) error { return c.Status(400).JSON([]string{"a", "b"}) })
		app.Get("/stream", func(c *fiber.Ctx) error {
			c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)
			c.Status(500).Context().SetBodyStream(strings.NewReader(`{"error":"pq: boom"}`), -1)
			return nil
		})
	})
	for path, want := range map[string]string{
		"/ok":     `{"message":"sql: database is closed"}`,
		"/text":   "record not found",
		"/array":  `["a","b"]`,
		"/stream": `{"error":"pq: boom"}`,
	} {
		if _, raw := rawCall(t, app, "GET", path); raw != want {
			t.Errorf("%s: %s, muốn giữ nguyên %s", path, raw, want)
		}
	}
}

// Câu tiếng Việt cụ thể handler đặt ở `error` (không có `message`) được dùng làm `message`, không bị câu chung theo status thay.
func TestErrorResponseFormat_VietnameseErrorBecomesMessage(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/x", func(c *fiber.Ctx) error {
			return c.Status(400).JSON(fiber.Map{"error": "Lớp đã đủ sĩ số, không thể thêm học viên."})
		})
	})
	_, body, raw := callJSON(t, app, "GET", "/x")
	if body["message"] != "Lớp đã đủ sĩ số, không thể thêm học viên." || body["error"] != "Lớp đã đủ sĩ số, không thể thêm học viên." || body["code"] != "ERR_INVALID_REQUEST" {
		t.Fatalf("/x: %s", raw)
	}
}

// Lỗi Go fiber.Error: mã riêng theo status (426, 405, ...), 4xx lạ không mượn câu của 400, lý do cụ thể được giữ.
func TestJSONErrorHandler_StatusSpecificCodesAndReason(t *testing.T) {
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/ws", func(c *fiber.Ctx) error { return fiber.ErrUpgradeRequired })
		app.Get("/teapot", func(c *fiber.Ctx) error { return fiber.ErrTeapot })
		app.Get("/reason", func(c *fiber.Ctx) error { return fiber.NewError(400, "validation failed") })
		app.Get("/vi", func(c *fiber.Ctx) error { return fiber.NewError(409, "Phòng đã đóng.") })
		app.Get("/leak", func(c *fiber.Ctx) error { return fiber.NewError(400, "invalid UUID length: 3") })
	})
	cases := []struct {
		method, path string
		status       int
		code         string
		message      string
		errorField   any
	}{
		{"GET", "/ws", 426, "ERR_UPGRADE_REQUIRED", statusMessages[426], nil},
		{"POST", "/ws", 405, "ERR_METHOD_NOT_ALLOWED", statusMessages[405], nil},
		{"GET", "/teapot", 418, "ERR_CLIENT_418", unknownClientErrorMessage, nil},
		{"GET", "/reason", 400, "ERR_INVALID_REQUEST", statusMessages[400], "validation failed"},
		{"GET", "/vi", 409, "ERR_CONFLICT", "Phòng đã đóng.", nil},
		{"GET", "/leak", 400, "ERR_INVALID_REQUEST", statusMessages[400], nil},
	}
	for _, tc := range cases {
		status, body, raw := callJSON(t, app, tc.method, tc.path)
		if status != tc.status || body["code"] != tc.code || body["message"] != tc.message || body["error"] != tc.errorField {
			t.Errorf("%s %s: %d %s, muốn %d %s %q error=%v", tc.method, tc.path, status, raw, tc.status, tc.code, tc.message, tc.errorField)
		}
	}
}

// Chỉ chữ tiếng Việt có dấu mới làm câu được coi là câu cho người dùng; dấu câu Unicode hay chữ ngoại ngữ thì không.
func TestHasVietnamese_OnlyVietnameseLetters(t *testing.T) {
	for s, want := range map[string]bool{
		"Không tìm thấy lớp":         true,
		"đ":                          true,
		"Ư":                          true,
		"Lỗi":                        true,
		"upload — failed":            false,
		"upload “report.pdf” failed": false,
		"loading…":                   false,
		"3×4 grid":                   false,
		"über naïve façade":          false,
		"plain ascii error":          false,
		"café closed":                true, // é cũng là chữ tiếng Việt (bé, mé)
	} {
		if got := hasVietnamese(s); got != want {
			t.Errorf("hasVietnamese(%q)=%v, muốn %v", s, got, want)
		}
	}
	// 5xx tiếng Anh có gạch dài không còn lọt ra client như câu tiếng Việt.
	app := newErrorFormatApp(func(app *fiber.App) {
		app.Get("/x", func(c *fiber.Ctx) error {
			return c.Status(500).JSON(fiber.Map{"message": "upload “a.pdf” failed — bucket unreachable"})
		})
	})
	_, body, raw := callJSON(t, app, "GET", "/x")
	if body["message"] != GenericErrorMessage || strings.Contains(raw, "bucket") {
		t.Fatalf("/x: %s", raw)
	}
}
