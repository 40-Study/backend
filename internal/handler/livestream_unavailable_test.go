package handler

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

// Q3-13 (QA3): LiveKit chưa cấu hình -> 503 ERR_LIVE_UNAVAILABLE với câu tiếng Việt, kể cả khi lỗi bị bọc.
func TestRespondForbiddenOrError_LivekitNotConfiguredIs503(t *testing.T) {
	app := fiber.New()
	wrapped := fmt.Errorf("failed to create livekit room: %w", service.ErrLivekitNotConfigured)
	app.Post("/x", func(c *fiber.Ctx) error { return respondForbiddenOrError(c, wrapped) })
	res, err := app.Test(httptest.NewRequest("POST", "/x", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	if res.StatusCode != fiber.StatusServiceUnavailable || body["code"] != "ERR_LIVE_UNAVAILABLE" {
		t.Fatalf("got %d %s", res.StatusCode, raw)
	}
	// Khác reason với "không gọi được" để web nói đúng việc cần làm.
	if body["reason"] != "LIVEKIT_NOT_CONFIGURED" {
		t.Errorf("reason = %v, muốn LIVEKIT_NOT_CONFIGURED", body["reason"])
	}
	msg, _ := body["message"].(string)
	if !strings.Contains(msg, "trực tuyến") || strings.Contains(strings.ToLower(msg), "api key") {
		t.Errorf("thông báo phải là tiếng Việt và không lộ chi tiết cấu hình: %q", msg)
	}
	if _, leaked := body["error"]; leaked {
		t.Errorf("không được trả chuỗi lỗi gốc: %s", raw)
	}
}

// Lỗi vào phòng/bắt đầu buổi trả status và code ổn định (trước đây đều là 500 với chuỗi lỗi thô).
func TestRespondForbiddenOrError_JoinAndStartFailuresHaveStableCodes(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
		extra  map[string]any
	}{
		{"không tìm thấy buổi", service.ErrSessionNotFound, fiber.StatusNotFound, "ERR_NOT_FOUND", map[string]any{"error": "session not found"}},
		{"buổi đã kết thúc", (&apperr.KnownError{Status: fiber.StatusConflict, Code: service.JoinCodeSessionEnded, Message: "Buổi học đã kết thúc."}).
			WithFields(map[string]any{"error": "session has ended"}), fiber.StatusConflict, service.JoinCodeSessionEnded, map[string]any{"error": "session has ended"}},
		{"LiveKit không gọi được", fmt.Errorf("failed to create livekit room: %w", service.ErrLivekitUnavailable),
			fiber.StatusServiceUnavailable, "ERR_LIVE_UNAVAILABLE", map[string]any{"reason": "LIVEKIT_UNREACHABLE"}},
		{"LiveKit từ chối request", fmt.Errorf("failed to create livekit room: %w", service.ErrLivekitRequestFailed),
			fiber.StatusBadGateway, "ERR_LIVE_ROOM_FAILED", map[string]any{"reason": "LIVEKIT_REQUEST_FAILED"}},
	}
	for _, c := range cases {
		app := fiber.New()
		app.Post("/x", func(ctx *fiber.Ctx) error { return respondForbiddenOrError(ctx, c.err) })
		res, err := app.Test(httptest.NewRequest("POST", "/x", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if res.StatusCode != c.status || body["code"] != c.code {
			t.Errorf("%s: got %d %s, muốn %d code %s", c.name, res.StatusCode, raw, c.status, c.code)
		}
		for k, v := range c.extra {
			if body[k] != v {
				t.Errorf("%s: %s = %v, muốn %v", c.name, k, body[k], v)
			}
		}
		if msg, _ := body["message"].(string); msg == "" {
			t.Errorf("%s: thiếu message: %s", c.name, raw)
		}
	}
}

// Lệnh quản trị LiveKit trong phòng (tắt mic, chia sẻ màn hình, khoá bảng, ...) lỗi: cùng mã như mở phòng, reason đã
// phân loại, câu thông báo nói về thao tác chứ không phải "không tạo được phòng", không lộ lỗi gốc (trước đây 500 thô).
func TestRespondForbiddenOrError_LivekitAdminCallFailures(t *testing.T) {
	raw := fmt.Errorf("twirp error unauthenticated: invalid token secret=abc")
	cases := []struct {
		name   string
		err    error
		status int
		code   string
		reason string
	}{
		{"không gọi được", &service.LivekitCallError{Op: "tắt mic", Kind: service.ErrLivekitUnavailable, Err: raw},
			fiber.StatusServiceUnavailable, "ERR_LIVE_UNAVAILABLE", "LIVEKIT_UNREACHABLE"},
		{"sai khoá/secret", &service.LivekitCallError{Op: "chia sẻ màn hình", Kind: service.ErrLivekitAuthFailed, Err: raw},
			fiber.StatusBadGateway, "ERR_LIVE_ROOM_FAILED", "LIVEKIT_AUTH_FAILED"},
		{"LiveKit từ chối khác", &service.LivekitCallError{Op: "khoá bảng", Kind: service.ErrLivekitRequestFailed, Err: raw},
			fiber.StatusBadGateway, "ERR_LIVE_ROOM_FAILED", "LIVEKIT_REQUEST_FAILED"},
		{"mở phòng sai khoá/secret", fmt.Errorf("failed to create livekit room: %w", service.ErrLivekitAuthFailed),
			fiber.StatusBadGateway, "ERR_LIVE_ROOM_FAILED", "LIVEKIT_AUTH_FAILED"},
	}
	for _, c := range cases {
		app := fiber.New()
		app.Post("/x", func(ctx *fiber.Ctx) error { return respondForbiddenOrError(ctx, c.err) })
		res, err := app.Test(httptest.NewRequest("POST", "/x", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if res.StatusCode != c.status || body["code"] != c.code || body["reason"] != c.reason {
			t.Errorf("%s: got %d %s, muốn %d %s %s", c.name, res.StatusCode, raw, c.status, c.code, c.reason)
		}
		msg, _ := body["message"].(string)
		_, isCall := c.err.(*service.LivekitCallError)
		if isCall && c.status == fiber.StatusBadGateway && strings.Contains(msg, "tạo được phòng") {
			t.Errorf("%s: lệnh trong phòng không được báo \"không tạo được phòng\": %q", c.name, msg)
		}
		if strings.Contains(string(raw), "secret") {
			t.Errorf("%s: lộ lỗi gốc: %s", c.name, raw)
		}
	}
}
