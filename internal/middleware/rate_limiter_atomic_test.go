package middleware

// GD0 B0d (review verify, Info): INCR + đặt hạn của RateLimiter là một bước (Lua); bộ đếm cũ thiếu TTL được đặt hạn lại;
// Redis lỗi -> 503 có code ERR_SERVICE_UNAVAILABLE.

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
)

func newAtomicLimiterApp(t *testing.T, rdb *redis.Client) *fiber.App {
	t.Helper()
	app := fiber.New()
	app.Get("/x", RateLimiter(rdb, RateLimitConfig{
		Max: 2, Window: time.Minute, KeyPrefix: "rate:atomic-test",
		KeyGenerator: func(*fiber.Ctx) string { return "u1" },
	}), func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	return app
}

func atomicGet(t *testing.T, app *fiber.App) (int, map[string]any) {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("GET", "/x", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp.StatusCode, m
}

func TestRateLimiter_IncrCoHanNguyenTu(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	app := newAtomicLimiterApp(t, rdb)
	const key = "rate:atomic-test:u1"

	if s, _ := atomicGet(t, app); s != 200 || mr.TTL(key) <= 0 || mr.TTL(key) > time.Minute {
		t.Fatalf("lượt 1: %d ttl=%v", s, mr.TTL(key))
	}
	// Bộ đếm "kẹt" không có hạn (kiểu INCR xong mà EXPIRE chưa chạy): lượt sau phải đặt hạn lại, không khoá vĩnh viễn.
	mr.SetTTL(key, 0)
	mr.Set(key, "5")
	if s, _ := atomicGet(t, app); s != fiber.StatusTooManyRequests || mr.TTL(key) <= 0 {
		t.Fatalf("bộ đếm thiếu hạn: %d ttl=%v", s, mr.TTL(key))
	}
	mr.FastForward(time.Minute + time.Second)
	if s, _ := atomicGet(t, app); s != 200 {
		t.Fatalf("hết cửa sổ phải mở lại: %d", s)
	}
}

func TestRateLimiter_RedisLoi503CoCode(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	app := newAtomicLimiterApp(t, rdb)
	mr.Close()
	if s, body := atomicGet(t, app); s != fiber.StatusServiceUnavailable || body["code"] != "ERR_SERVICE_UNAVAILABLE" || body["error"] == nil {
		t.Fatalf("Redis lỗi: %d %v", s, body)
	}
}
