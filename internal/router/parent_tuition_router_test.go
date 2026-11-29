package router

// Discord #8: route trả hộ đơn của con qua router THẬT (AuthMiddleware + Idempotency trên miniredis), service giả.
//  - payment-intent thiếu Idempotency-Key -> 400, service không được gọi.
//  - cùng key gửi lại -> phát lại nguyên body lần đầu (Idempotent-Replay: true), service chỉ chạy MỘT lần.
//  - cùng key cho đơn khác -> chạy thật (key gắn với đơn).
//  - lỗi nghiệp vụ không bị lưu: gửi lại cùng key sau lỗi được chạy lại.
//  - C6: vai PARENT đi được route trả hộ nhưng /orders/:id/payment-intent vẫn 403 ERR_PARENT_CANNOT_PURCHASE.

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type fakeTuitionSvc struct {
	service.ParentTuitionServiceInterface
	intents int
	err     error
}

func (f *fakeTuitionSvc) CreatePaymentIntent(_ context.Context, _, _, orderID uuid.UUID, method string) (*dto.PaymentIntentResponse, error) {
	f.intents++
	if f.err != nil {
		return nil, f.err
	}
	// Mã khác nhau mỗi lần chạy thật: bản phát lại phải giữ mã của lần đầu.
	return &dto.PaymentIntentResponse{OrderID: orderID, PaymentCode: "CODE" + uuid.NewString()[:6], Amount: decimal.NewFromInt(100), Currency: "VND"}, nil
}

type tuitionRouteResp struct {
	status int
	body   string
	replay string
}

func TestParentTuitionRoutes_IdempotentPaymentIntentAndC6(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "parent-tuition-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}

	svc := &fakeTuitionSvc{}
	app := fiber.New()
	api := app.Group("/api")
	SetupParentTuitionRoutes(api, cfg, handler.NewParentTuitionHandler(svc), rdb)
	SetupOrderRoutes(api, cfg, handler.NewOrderHandler(nil, nil, nil), nil, rdb, middleware.NewPermissionChecker(nil, nil, nil, nil), nil)

	uid := uuid.New()
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(uid.String()), 1, 0).Err(); err != nil {
		t.Fatal(err)
	}
	tok, _, err := utils.GenerateTokens(cfg, uid, uuid.New(), "PARENT", nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	post := func(path, key string) tuitionRouteResp {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"payment_method":"qr_transfer"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		if key != "" {
			req.Header.Set(middleware.IdempotencyKeyHeader, key)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return tuitionRouteResp{resp.StatusCode, string(raw), resp.Header.Get(middleware.IdempotencyReplayHeader)}
	}
	child := uuid.NewString()
	orderA, orderB := uuid.NewString(), uuid.NewString()
	pathA := "/api/parent/children/" + child + "/orders/" + orderA + "/payment-intent"
	pathB := "/api/parent/children/" + child + "/orders/" + orderB + "/payment-intent"

	if r := post(pathA, ""); r.status != fiber.StatusBadRequest || !strings.Contains(r.body, "ERR_IDEMPOTENCY_KEY_REQUIRED") || svc.intents != 0 {
		t.Fatalf("thiếu key: %d %s (service gọi %d lần), muốn 400 ERR_IDEMPOTENCY_KEY_REQUIRED và không gọi service", r.status, r.body, svc.intents)
	}

	first := post(pathA, "key-1")
	if first.status != fiber.StatusOK || first.replay != "" {
		t.Fatalf("lần đầu: %d %s replay=%q", first.status, first.body, first.replay)
	}
	again := post(pathA, "key-1")
	if again.status != fiber.StatusOK || again.body != first.body || again.replay != "true" || svc.intents != 1 {
		t.Fatalf("gửi lại cùng key: %d replay=%q body khớp=%v, service gọi %d lần; muốn phát lại đúng body, 1 lần",
			again.status, again.replay, again.body == first.body, svc.intents)
	}
	if other := post(pathB, "key-1"); other.status != fiber.StatusOK || other.replay != "" || svc.intents != 2 {
		t.Fatalf("cùng key cho đơn khác phải chạy thật: %d replay=%q, service gọi %d lần", other.status, other.replay, svc.intents)
	}

	svc.err = apperr.NotFound("Không tìm thấy đơn hàng.")
	pathC := "/api/parent/children/" + child + "/orders/" + uuid.NewString() + "/payment-intent"
	if r := post(pathC, "key-2"); r.status != fiber.StatusNotFound {
		t.Fatalf("lỗi nghiệp vụ: %d %s, muốn 404", r.status, r.body)
	}
	svc.err = nil
	if r := post(pathC, "key-2"); r.status != fiber.StatusOK || r.replay != "" || svc.intents != 4 {
		t.Fatalf("sau lỗi, cùng key phải chạy lại: %d replay=%q, service gọi %d lần", r.status, r.replay, svc.intents)
	}

	// C6 giữ nguyên: cùng token PARENT, route mua của chính mình vẫn bị chặn.
	if r := post("/api/orders/"+orderA+"/payment-intent", "key-3"); r.status != fiber.StatusForbidden || !strings.Contains(r.body, "ERR_PARENT_CANNOT_PURCHASE") {
		t.Fatalf("C6: /orders/:id/payment-intent với vai PARENT = %d %s, muốn 403 ERR_PARENT_CANNOT_PURCHASE", r.status, r.body)
	}
}
