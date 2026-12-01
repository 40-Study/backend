package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// stubSendService: chỉ SendMessage được gọi; các method khác của interface không dùng tới.
type stubSendService struct {
	service.ConversationServiceInterface
	err error
}

func (s stubSendService) SendMessage(context.Context, uuid.UUID, uuid.UUID, dto.SendMessageRequest) (*dto.MessageResponse, error) {
	return nil, s.err
}

// Lỗi tệp đính kèm khi gửi tin giữ đúng status + code (trước đây mọi lỗi gửi tin đều thành 400 không mã).
func TestSendMessage_LoiTepDinhKemGiuStatusVaMa(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{service.ErrMessageAttachmentNotFound, 404, "ATTACHMENT_NOT_FOUND"},
		{service.ErrMessageAttachmentUsed, 409, "ATTACHMENT_ALREADY_USED"},
		{service.ErrMessageAttachmentTooMany, 400, "TOO_MANY_ATTACHMENTS"},
	}
	for _, tc := range cases {
		app := fiber.New()
		uid := uuid.New()
		app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", uid); return c.Next() })
		app.Post("/conversations/:id/messages", NewMessageHandler(stubSendService{err: tc.err}).SendMessage)
		req := httptest.NewRequest("POST", "/conversations/"+uuid.NewString()+"/messages", bytes.NewBufferString(`{"attachments":["`+uuid.NewString()+`"]}`))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req)
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ Code string }
		_ = json.NewDecoder(resp.Body).Decode(&body)
		if resp.StatusCode != tc.status || body.Code != tc.code {
			t.Errorf("%v: muốn %d %s, nhận %d %s", tc.err, tc.status, tc.code, resp.StatusCode, body.Code)
		}
	}
}

// Upload không đăng nhập -> 401; thiếu file -> 400 ATTACHMENT_FILE_REQUIRED (service kiểm trước khi đụng MinIO).
func TestMessageAttachmentUpload_ThieuFileVaChuaDangNhap(t *testing.T) {
	h := NewMessageAttachmentHandler(service.NewMessageAttachmentService(nil, nil, "b"))
	app := fiber.New()
	app.Post("/anon", h.Upload)
	app.Post("/auth", func(c *fiber.Ctx) error { c.Locals("user_id", uuid.New()); return c.Next() }, h.Upload)

	resp, _ := app.Test(httptest.NewRequest("POST", "/anon", nil))
	if resp.StatusCode != 401 {
		t.Fatalf("chưa đăng nhập phải 401, nhận %d", resp.StatusCode)
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("other", "x")
	_ = w.Close()
	req := httptest.NewRequest("POST", "/auth", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, _ = app.Test(req)
	var body struct{ Code string }
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if resp.StatusCode != 400 || body.Code != "ATTACHMENT_FILE_REQUIRED" {
		t.Fatalf("thiếu file phải 400 ATTACHMENT_FILE_REQUIRED, nhận %d %s", resp.StatusCode, body.Code)
	}
}
