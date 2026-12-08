package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

// respondLivePollError phải giữ mã ổn định cho web và không lộ lỗi hạ tầng.
func TestRespondLivePollError_StatusAndCode(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string // khoá "code" hoặc "message" mang mã ổn định
	}{
		{"không phải thành viên phiên", service.ErrNotSessionMember, 403, "NOT_SESSION_MEMBER"},
		{"bị kick", service.ErrParticipantKicked, 403, "KICKED"},
		{"người ngoài lớp", service.ErrClassNotFound, 404, ""},
		{"phiên không tồn tại", service.ErrSessionNotFound, 404, "ERR_NOT_FOUND"},
		{"câu hỏi đã đóng", apperr.ConflictCode("POLL_CLOSED", "Đã đóng"), 409, "POLL_CLOSED"},
		{"lựa chọn sai", apperr.BadRequestCode("POLL_INVALID_OPTION", "Sai"), 400, "POLL_INVALID_OPTION"},
		{"kết quả chưa công bố", apperr.ForbiddenCode("POLL_RESULTS_HIDDEN", "Ẩn"), 403, "POLL_RESULTS_HIDDEN"},
		{"lỗi hạ tầng", errors.New("pq: connection refused host=db"), 500, "ERR_INTERNAL"},
	}
	for _, c := range cases {
		app := fiber.New()
		app.Get("/", func(ctx *fiber.Ctx) error { return respondLivePollError(ctx, c.err) })
		resp, err := app.Test(httptest.NewRequest("GET", "/", nil))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != c.status {
			t.Fatalf("%s: status = %d, muốn %d (%s)", c.name, resp.StatusCode, c.status, raw)
		}
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if c.code != "" && body["code"] != c.code && body["message"] != c.code {
			t.Fatalf("%s: body = %s, muốn mã %s", c.name, raw, c.code)
		}
		if strings.Contains(string(raw), "connection refused") {
			t.Fatalf("%s: lộ lỗi hạ tầng: %s", c.name, raw)
		}
	}
}
