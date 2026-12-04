package middleware

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// pfoUOR / pfoRoles: repo org role giả — user giữ đúng một org role (roleID) trong orgID.
type pfoUOR struct {
	repository.UserOrganizationRoleRepositoryInterface
	user, org, role uuid.UUID
}

func (f pfoUOR) FindByUserAndOrganization(_ context.Context, userID, orgID uuid.UUID, _ string) ([]model.UserOrganizationRole, error) {
	if userID == f.user && orgID == f.org {
		return []model.UserOrganizationRole{{UserID: userID, OrganizationID: orgID, RoleID: f.role, Status: model.UserOrgRoleStatusActive}}, nil
	}
	return nil, nil
}

type pfoRoles struct {
	repository.RoleRepositoryInterface
	perms map[uuid.UUID][]string
}

func (f pfoRoles) GetRoleByID(_ context.Context, id uuid.UUID) (*model.Role, error) {
	if _, ok := f.perms[id]; !ok {
		return nil, nil
	}
	r := &model.Role{Status: model.RoleStatusActive}
	r.ID = id
	return r, nil
}

func (f pfoRoles) GetPermissionsByRoleID(_ context.Context, id uuid.UUID) ([]model.Permission, error) {
	var out []model.Permission
	for _, p := range f.perms[id] {
		out = append(out, model.Permission{Name: p})
	}
	return out, nil
}

func TestPlatformFeeOrgAccess(t *testing.T) {
	user, org, otherOrg, role := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	checker := func(perms ...string) *PermissionChecker {
		return NewPermissionChecker(nil, nil, pfoUOR{user: user, org: org, role: role}, pfoRoles{perms: map[uuid.UUID][]string{role: perms}})
	}
	cases := []struct {
		name       string
		pc         *PermissionChecker
		pay        bool
		activeRole string
		activeOrg  *uuid.UUID
		wantOrg    bool
	}{
		{"FEE_MANAGE đóng được", checker("ORG_PLATFORM_FEE_MANAGE"), true, "ORG_ACCOUNTANT", &org, true},
		{"FEE_MANAGE xem được", checker("ORG_PLATFORM_FEE_MANAGE"), false, "ORG_ADMIN", &org, true},
		{"FINANCE_VIEW chỉ xem", checker("ORG_FINANCE_VIEW"), false, "KE_TOAN_XEM", &org, true},
		{"FINANCE_VIEW không tạo / kiểm tra thanh toán", checker("ORG_FINANCE_VIEW"), true, "KE_TOAN_XEM", &org, false},
		{"không quyền phí sàn (giáo vụ)", checker("ORG_CLASSES_MANAGE"), false, "ORG_ACADEMIC", &org, false},
		{"TEACHER bỏ qua kiểm tra tổ chức", checker("ORG_PLATFORM_FEE_MANAGE"), true, "TEACHER", &org, false},
		{"repo nil: thất bại đóng", NewPermissionChecker(nil, nil, nil, nil), true, "ORG_OWNER", &org, false},
		{"không có org role ở tổ chức đang chọn", checker("ORG_PLATFORM_FEE_MANAGE"), true, "ORG_OWNER", &otherOrg, false},
		{"không chọn tổ chức", checker("ORG_PLATFORM_FEE_MANAGE"), true, "ORG_OWNER", nil, false},
		{"vai miễn khoá STUDENT", checker("ORG_PLATFORM_FEE_MANAGE"), true, "STUDENT", &org, false},
		{"vai miễn khoá ORG_STUDENT", checker("ORG_PLATFORM_FEE_MANAGE"), false, "ORG_STUDENT", &org, false},
		{"vai miễn khoá PARENT", checker("ORG_PLATFORM_FEE_MANAGE"), true, "PARENT", &org, false},
		{"vai miễn khoá SYSTEM_ADMIN", checker("ORG_PLATFORM_FEE_MANAGE"), true, "SYSTEM_ADMIN", &org, false},
		{"active_role rỗng", checker("ORG_PLATFORM_FEE_MANAGE"), true, "", &org, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotOrg any
			app := fiber.New()
			app.Use(func(c *fiber.Ctx) error {
				c.Locals("user_id", user)
				c.Locals("active_role", tc.activeRole)
				if tc.activeOrg != nil {
					c.Locals("active_org_id", *tc.activeOrg)
				}
				return c.Next()
			})
			app.All("/", tc.pc.PlatformFeeOrgAccess(tc.pay), func(c *fiber.Ctx) error {
				gotOrg = c.Locals(PlatformFeeOrgLocal)
				return c.SendStatus(fiber.StatusOK)
			})
			resp, err := app.Test(httptest.NewRequest("POST", "/", nil))
			if err != nil || resp.StatusCode != fiber.StatusOK {
				t.Fatalf("status %v err %v", resp.StatusCode, err)
			}
			id, has := gotOrg.(uuid.UUID)
			if has != tc.wantOrg || (has && id != org) {
				t.Fatalf("Locals %s = %v, muốn có=%v", PlatformFeeOrgLocal, gotOrg, tc.wantOrg)
			}
		})
	}

	t.Run("không có user_id: 401", func(t *testing.T) {
		app := fiber.New()
		app.All("/", checker().PlatformFeeOrgAccess(true), func(c *fiber.Ctx) error { return c.SendStatus(200) })
		resp, _ := app.Test(httptest.NewRequest("POST", "/", nil))
		if resp.StatusCode != fiber.StatusUnauthorized {
			t.Fatalf("status %d", resp.StatusCode)
		}
	})
}
