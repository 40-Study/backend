package router

// GD0 B0e (không DB): route phí sàn THẬT (AuthMiddleware -> PlatformFeeOrgAccess -> handler) với org role giả. Người chỉ
// có ORG_FINANCE_VIEW gọi POST tạo hoá đơn / kiểm tra thanh toán nhận 403 PLATFORM_FEE_NOT_PARTNER trước khi chạm service.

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
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type pfAccessUOR struct {
	repository.UserOrganizationRoleRepositoryInterface
	user, org, role uuid.UUID
}

func (f pfAccessUOR) FindByUserAndOrganization(_ context.Context, userID, orgID uuid.UUID, _ string) ([]model.UserOrganizationRole, error) {
	if userID == f.user && orgID == f.org {
		return []model.UserOrganizationRole{{UserID: userID, OrganizationID: orgID, RoleID: f.role, Status: model.UserOrgRoleStatusActive}}, nil
	}
	return nil, nil
}

type pfAccessRoles struct {
	repository.RoleRepositoryInterface
	role  uuid.UUID
	perms []string
}

func (f pfAccessRoles) GetRoleByID(_ context.Context, id uuid.UUID) (*model.Role, error) {
	if id != f.role {
		return nil, nil
	}
	r := &model.Role{Status: model.RoleStatusActive}
	r.ID = id
	return r, nil
}

func (f pfAccessRoles) GetPermissionsByRoleID(_ context.Context, id uuid.UUID) ([]model.Permission, error) {
	var out []model.Permission
	for _, p := range f.perms {
		out = append(out, model.Permission{Name: p})
	}
	return out, nil
}

func TestPlatformFeeRoutes_FinanceViewOnlyCannotCreateOrVerify(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "b0e-finance-view", JWTAccessExpiration: time.Minute, JWTRefreshExpiration: time.Hour}
	user, org, role := uuid.New(), uuid.New(), uuid.New()
	if err := rdb.Set(context.Background(), constants.KeyUserVersion(user.String()), 1, 0).Err(); err != nil {
		t.Fatal(err)
	}
	pc := middleware.NewPermissionChecker(nil, nil, pfAccessUOR{user: user, org: org, role: role},
		pfAccessRoles{role: role, perms: []string{"ORG_FINANCE_VIEW"}})
	app := fiber.New()
	// Service nil: cả hai route phải dừng ở bước xác định chủ phí sàn, không chạm service.
	SetupPlatformFeeRoutes(app.Group("/api"), cfg, handler.NewPlatformFeeHandler(nil), rdb, pc, &auditSpyRouter{})
	tok, _, err := utils.GenerateTokens(cfg, user, uuid.New(), "KE_TOAN_XEM", &org, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/platform-fee/invoices", "/api/platform-fee/invoices/" + uuid.NewString() + "/verify"} {
		req := httptest.NewRequest("POST", path, strings.NewReader(`{"period":"MONTHLY"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tok)
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if resp.StatusCode != fiber.StatusForbidden || body["code"] != "PLATFORM_FEE_NOT_PARTNER" {
			t.Errorf("POST %s với chỉ ORG_FINANCE_VIEW: %d %v, muốn 403 PLATFORM_FEE_NOT_PARTNER", path, resp.StatusCode, body)
		}
	}
}
