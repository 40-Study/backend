package router

// POST /api/attachments/upload: route THẬT + AuthMiddleware THẬT + limiter THẬT (miniredis). Hạn mức tính theo user:
// lần thứ perMinute+1 trong một phút là 429 ATTACHMENT_RATE_LIMITED kèm retry_after; user khác không bị ảnh hưởng.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

func TestMessageAttachmentUpload_GioiHanTheoNguoiDung(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "attachment-upload-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	tok := func() string {
		id := uuid.New()
		if err := rdb.Set(context.Background(), constants.KeyUserVersion(id.String()), int64(1), 0).Err(); err != nil {
			t.Fatal(err)
		}
		s, _, err := utils.GenerateTokens(cfg, id, uuid.New(), "STUDENT", nil, 1)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	// Không gửi tệp: service trả 400 ATTACHMENT_FILE_REQUIRED trước khi chạm repo/MinIO, đủ để đếm lượt qua limiter.
	svc := service.NewMessageAttachmentService(nil, nil, "bucket")
	app := fiber.New()
	SetupMessageAttachmentRoutes(app.Group("/api"), cfg, handler.NewMessageAttachmentHandler(svc), rdb, 3)

	post := func(token string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/api/attachments/upload", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		return resp.StatusCode, body
	}

	if status, _ := post(""); status != fiber.StatusUnauthorized {
		t.Fatalf("chưa đăng nhập phải 401, nhận %d", status)
	}
	a := tok()
	for i := 0; i < 3; i++ {
		if status, _ := post(a); status != fiber.StatusBadRequest {
			t.Fatalf("lần %d trong hạn mức phải tới handler (400 thiếu tệp), nhận %d", i+1, status)
		}
	}
	status, body := post(a)
	if status != fiber.StatusTooManyRequests || body["code"] != service.MessageUploadRateLimitedCode || body["message"] == "" {
		t.Fatalf("lần 4 phải 429 %s, nhận %d %v", service.MessageUploadRateLimitedCode, status, body)
	}
	if ra, _ := body["retry_after"].(float64); ra <= 0 || ra > 60 {
		t.Fatalf("retry_after phải trong (0, 60], nhận %v", body["retry_after"])
	}
	if status, _ := post(tok()); status != fiber.StatusBadRequest {
		t.Fatalf("user khác không bị ảnh hưởng, nhận %d", status)
	}

	del := func(token, id string) int {
		req := httptest.NewRequest("DELETE", "/api/attachments/"+id, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	if status := del("", uuid.NewString()); status != fiber.StatusUnauthorized {
		t.Fatalf("gỡ tệp khi chưa đăng nhập phải 401, nhận %d", status)
	}
	if status := del(tok(), "khong-phai-uuid"); status != fiber.StatusNotFound {
		t.Fatalf("id sai định dạng phải 404, nhận %d", status)
	}
}
