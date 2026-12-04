package router

// Review PR #81, MAJOR-1: POST /family/link-requests có rate-limit THEO IP (gộp mọi tài khoản),
// để không dùng nhiều tài khoản phụ huynh từ cùng máy để dò email học sinh. Route THẬT +
// AuthMiddleware THẬT (miniredis) + handler THẬT; chỉ service được fake.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type plFakeService struct {
	service.ParentLinkServiceInterface
	created int

	permissionCalls []dto.UpdateParentPermissionsDto
}

func (f *plFakeService) CreateRequest(ctx context.Context, parentID uuid.UUID, req dto.CreateParentLinkRequestDto) (*dto.ParentLinkRequestDto, error) {
	f.created++
	return &dto.ParentLinkRequestDto{ID: uuid.NewString(), Status: "pending", StudentEmail: req.StudentEmail}, nil
}

func (f *plFakeService) ListSent(ctx context.Context, parentID uuid.UUID) ([]dto.ParentLinkRequestDto, error) {
	return []dto.ParentLinkRequestDto{}, nil
}

func TestParentLinkRoutes_CreateRequestRateLimitedPerIPAcrossAccounts(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "parent-link-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	token := func() string {
		id := uuid.New()
		if err := rdb.Set(context.Background(), constants.KeyUserVersion(id.String()), int64(1), 0).Err(); err != nil {
			t.Fatalf("seed user_version: %v", err)
		}
		s, _, err := utils.GenerateTokens(cfg, id, uuid.New(), "PARENT", nil, 1)
		if err != nil {
			t.Fatalf("GenerateTokens: %v", err)
		}
		return s
	}

	svc := &plFakeService{}
	app := fiber.New()
	SetupParentLinkRoutes(app.Group("/api"), cfg, handler.NewParentLinkHandler(svc), rdb)
	do := func(method, path, tok, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp.StatusCode
	}

	// Mỗi lượt dùng một tài khoản MỚI: hạn mức theo tài khoản không bao giờ chạm, chỉ IP chặn.
	body := `{"student_email":"hs@40study.test","relationship":"parent","student_date_of_birth":"2011-05-20"}`
	for i := 0; i < parentLinkIPMaxPerHour; i++ {
		if code := do("POST", "/api/family/link-requests", token(), body); code != fiber.StatusCreated {
			t.Fatalf("lượt %d = %d, muốn 201", i+1, code)
		}
	}
	if code := do("POST", "/api/family/link-requests", token(), body); code != fiber.StatusTooManyRequests {
		t.Fatalf("vượt hạn mức IP bằng tài khoản mới = %d, muốn 429", code)
	}
	if svc.created != parentLinkIPMaxPerHour {
		t.Fatalf("service được gọi %d lần, muốn %d", svc.created, parentLinkIPMaxPerHour)
	}
	// Chỉ route gửi bị giới hạn; xem danh sách vẫn được.
	if code := do("GET", "/api/family/link-requests/sent", token(), ""); code != fiber.StatusOK {
		t.Fatalf("GET sent sau khi bị chặn gửi = %d, muốn 200", code)
	}
}

func (f *plFakeService) UpdateParentPermissions(ctx context.Context, studentID, parentID uuid.UUID, req dto.UpdateParentPermissionsDto) (*dto.LinkedParentDto, error) {
	f.permissionCalls = append(f.permissionCalls, req)
	return &dto.LinkedParentDto{LinkUserDto: dto.LinkUserDto{ID: parentID.String()}}, nil
}

// PATCH /family/parents/:id/permissions: cần đăng nhập, id phải là UUID, body sai kiểu bị chặn ở
// handler (không tới service), body đúng tới service với đúng các trường đã gửi.
func TestParentLinkRoutes_UpdateParentPermissions(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "parent-link-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	userID := uuid.New()
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(userID.String()), int64(1), 0).Err(); err != nil {
		t.Fatalf("seed user_version: %v", err)
	}
	tok, _, err := utils.GenerateTokens(cfg, userID, uuid.New(), "STUDENT", nil, 1)
	if err != nil {
		t.Fatalf("GenerateTokens: %v", err)
	}

	svc := &plFakeService{}
	app := fiber.New()
	SetupParentLinkRoutes(app.Group("/api"), cfg, handler.NewParentLinkHandler(svc), rdb)
	do := func(path, bearer, body string) int {
		req := httptest.NewRequest("PATCH", path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("PATCH %s: %v", path, err)
		}
		return resp.StatusCode
	}
	path := "/api/family/parents/" + uuid.NewString() + "/permissions"

	if code := do(path, "", `{"can_view_grades":false}`); code != fiber.StatusUnauthorized {
		t.Fatalf("chưa đăng nhập = %d, muốn 401", code)
	}
	if code := do("/api/family/parents/not-a-uuid/permissions", tok, `{"can_view_grades":false}`); code != fiber.StatusBadRequest {
		t.Fatalf("id sai định dạng = %d, muốn 400", code)
	}
	if code := do(path, tok, `{"can_view_grades":"no"}`); code != fiber.StatusBadRequest {
		t.Fatalf("giá trị không phải boolean = %d, muốn 400", code)
	}
	if len(svc.permissionCalls) != 0 {
		t.Fatalf("yêu cầu không hợp lệ vẫn tới service: %+v", svc.permissionCalls)
	}
	if code := do(path, tok, `{"can_view_grades":false}`); code != fiber.StatusOK {
		t.Fatalf("body hợp lệ = %d, muốn 200", code)
	}
	if len(svc.permissionCalls) != 1 {
		t.Fatalf("service được gọi %d lần, muốn 1", len(svc.permissionCalls))
	}
	got := svc.permissionCalls[0]
	if got.CanViewGrades == nil || *got.CanViewGrades || got.CanViewProgress != nil || got.CanViewAttendance != nil {
		t.Fatalf("service nhận sai các trường: %+v", got)
	}
}

// Mọi route /family có :id: id không phải UUID dừng ở handler với 400 INVALID_ID, KHÔNG gọi service.
// plFakeService không cài các method này (embedded interface nil), nên handler chạy tiếp là panic ngay.
func TestParentLinkRoutes_InvalidIDStopsBeforeService(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "parent-link-route-test-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	userID := uuid.New()
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(userID.String()), int64(1), 0).Err(); err != nil {
		t.Fatalf("seed user_version: %v", err)
	}
	tok, _, err := utils.GenerateTokens(cfg, userID, uuid.New(), "STUDENT", nil, 1)
	if err != nil {
		t.Fatalf("GenerateTokens: %v", err)
	}
	app := fiber.New()
	SetupParentLinkRoutes(app.Group("/api"), cfg, handler.NewParentLinkHandler(&plFakeService{}), rdb)

	cases := []struct{ name, method, path, body string }{
		{"phụ huynh rút yêu cầu", "POST", "/api/family/link-requests/not-a-uuid/cancel", ""},
		{"học sinh trả lời yêu cầu", "POST", "/api/family/link-requests/not-a-uuid/respond", `{"action":"accept"}`},
		{"phụ huynh huỷ liên kết con", "DELETE", "/api/family/children/not-a-uuid", ""},
		{"học sinh huỷ liên kết phụ huynh", "DELETE", "/api/family/parents/not-a-uuid", ""},
		{"học sinh đổi quyền xem", "PATCH", "/api/family/parents/not-a-uuid/permissions", `{"can_view_grades":false}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+tok)
			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatalf("%s %s: %v", tc.method, tc.path, err)
			}
			var body struct{ Code, Message string }
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("đọc body: %v", err)
			}
			if resp.StatusCode != fiber.StatusBadRequest || body.Code != "INVALID_ID" || body.Message == "" {
				t.Fatalf("muốn 400 INVALID_ID kèm message, nhận %d %+v", resp.StatusCode, body)
			}
		})
	}
}
