package router

// Phụ huynh mua cho con: POST /parent/children/:id/orders qua router THẬT (AuthMiddleware), service giả.
//  - thiếu Idempotency-Key -> 400, service không được gọi; có key -> service nhận đúng key, phụ huynh, con, body.
//  - lỗi nghiệp vụ trả đúng mã (đã học, trùng lịch); body sai -> 400 ERR_VALIDATION.
//  - C6 giữ nguyên: cùng token PARENT, POST /orders và POST /cart vẫn 403 ERR_PARENT_CANNOT_PURCHASE.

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
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type fakeChildOrderSvc struct {
	service.ParentTuitionServiceInterface
	calls         int
	parent, child uuid.UUID
	key           string
	req           dto.ParentChildOrderRequest
	err           error
}

func (f *fakeChildOrderSvc) CreateChildOrder(_ context.Context, parentID, childID uuid.UUID, key string, req dto.ParentChildOrderRequest) (*dto.ParentChildOrderDTO, error) {
	f.calls++
	f.parent, f.child, f.key, f.req = parentID, childID, key, req
	if f.err != nil {
		return nil, f.err
	}
	return &dto.ParentChildOrderDTO{OrderResponse: dto.OrderResponse{ID: uuid.New(), Status: "pending", PurchasedByParent: true}, PaymentState: dto.PaymentStatePending}, nil
}

func TestParentChildOrderRoute_CreatesWithKeyAndKeepsC6(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "parent-child-order-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}

	svc := &fakeChildOrderSvc{}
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
	post := func(path, key, body string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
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
		return resp.StatusCode, string(raw)
	}
	child := uuid.New()
	course, class := uuid.New(), uuid.New()
	path := "/api/parent/children/" + child.String() + "/orders"
	body := `{"course_ids":["` + course.String() + `"],"class_selections":[{"course_id":"` + course.String() + `","class_id":"` + class.String() + `"}],"coupon_code":"CON10"}`

	if st, b := post(path, "", body); st != fiber.StatusBadRequest || !strings.Contains(b, "ERR_IDEMPOTENCY_KEY_REQUIRED") || svc.calls != 0 {
		t.Fatalf("thiếu key: %d %s (gọi %d lần)", st, b, svc.calls)
	}
	if st, b := post(path, strings.Repeat("k", 129), body); st != fiber.StatusBadRequest || !strings.Contains(b, "IDEMPOTENCY_KEY_INVALID") || svc.calls != 0 {
		t.Fatalf("key quá dài: %d %s", st, b)
	}
	if st, b := post(path, "k-1", `{"course_ids":[]}`); st != fiber.StatusBadRequest || !strings.Contains(b, "ERR_VALIDATION") || svc.calls != 0 {
		t.Fatalf("không có khoá: %d %s", st, b)
	}
	st, b := post(path, "k-1", body)
	if st != fiber.StatusCreated || !strings.Contains(b, `"purchased_by_parent":true`) || svc.calls != 1 {
		t.Fatalf("tạo đơn: %d %s", st, b)
	}
	if svc.parent != uid || svc.child != child || svc.key != "k-1" || svc.req.CouponCode != "CON10" ||
		len(svc.req.ClassSelections) != 1 || svc.req.ClassSelections[0].ClassID != class {
		t.Fatalf("service nhận parent=%s child=%s key=%q req=%+v", svc.parent, svc.child, svc.key, svc.req)
	}

	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{apperr.ConflictCode(service.ChildAlreadyEnrolledCode, "Con đã học khoá học này rồi."), fiber.StatusConflict, service.ChildAlreadyEnrolledCode},
		{apperr.ConflictCode(service.ScheduleConflictCode, "Lớp này trùng giờ."), fiber.StatusConflict, service.ScheduleConflictCode},
		{apperr.ForbiddenCode("ERR_CHILD_NOT_LINKED", "Không có quyền."), fiber.StatusForbidden, "ERR_CHILD_NOT_LINKED"},
		{service.ErrVoucherPerUserLimitExceeded, fiber.StatusBadRequest, "ERR_VOUCHER_USAGE_LIMIT"},
	} {
		svc.err = tc.err
		if st, b := post(path, uuid.NewString(), body); st != tc.status || !strings.Contains(b, tc.code) {
			t.Errorf("%v: %d %s, muốn %d %s", tc.err, st, b, tc.status, tc.code)
		}
	}

	// C6: phụ huynh vẫn không tự mua qua route chung.
	for _, p := range []string{"/api/orders", "/api/orders/"} {
		if st, b := post(p, "k-c6", `{"source":"buy_now","course_ids":["`+course.String()+`"]}`); st != fiber.StatusForbidden || !strings.Contains(b, "ERR_PARENT_CANNOT_PURCHASE") {
			t.Fatalf("C6 %s: %d %s, muốn 403 ERR_PARENT_CANNOT_PURCHASE", p, st, b)
		}
	}
}
