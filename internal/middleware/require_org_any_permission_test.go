package middleware

// GD0 B0b: RequireOrgAnyPermission cùng luật RequireOrgPermission (đã cứng hoá ở B0a) nhưng any-of: quản trị hệ thống theo vai
// đang chọn (SYSTEM_SETTINGS_MANAGE + một trong các quyền), hoặc org role active của ĐÚNG tổ chức trên URL có một trong các
// quyền và tổ chức đó là active_org_id. System role ORG_OWNER (mang quyền tổ chức trong data/roles.json) không qua ở tổ chức
// nào nếu không có org role ở đó. Không truyền quyền nào: không ai qua. Không cần DB.

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestRequireOrgAnyPermission_MaTran(t *testing.T) {
	roles := loadSeedRoles(t)
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	orgA, orgB := uuid.New(), uuid.New()
	orgRoles, userOrgRoles := &arOrgRoles{}, &arUserOrgRoles{}
	pc := NewPermissionChecker(users, &arSystemRoles{byName: roles}, userOrgRoles, orgRoles)

	viewer := uuid.New() // chỉ ORG_CLASSES_VIEW ở A
	userOrgRoles.grant(viewer, orgA, orgRoles.add("XEM_LOP", "ORG_CLASSES_VIEW"))
	manager := uuid.New() // chỉ ORG_CLASSES_MANAGE ở A
	userOrgRoles.grant(manager, orgA, orgRoles.add("QUAN_LY_LOP", "ORG_CLASSES_MANAGE"))
	accountant := uuid.New() // vai tổ chức không có quyền lớp
	userOrgRoles.grant(accountant, orgA, orgRoles.add("ORG_ACCOUNTANT", "ORG_FINANCE_VIEW", "REPORTS_VIEW_ORG"))
	legacyMembers := uuid.New() // chỉ ORG_MEMBERS_MANAGE: không còn là cổng quản lý lớp
	userOrgRoles.grant(legacyMembers, orgA, orgRoles.add("QUAN_LY_THANH_VIEN", "ORG_MEMBERS_MANAGE"))
	sysOwner := uuid.New() // system role ORG_OWNER, không có org role
	users.held[sysOwner] = []uuid.UUID{roles["ORG_OWNER"].id}
	admin := uuid.New()
	users.held[admin] = []uuid.UUID{roles["SYSTEM_ADMIN"].id, roles["STUDENT"].id}

	gate := pc.RequireOrgAnyPermission("organization_id", "ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE")
	status := func(g fiber.Handler, userID uuid.UUID, role string, active *uuid.UUID, target string) int {
		app := fiber.New()
		app.Get("/organizations/:organization_id/classes", func(c *fiber.Ctx) error {
			if userID != uuid.Nil {
				c.Locals("user_id", userID)
			}
			c.Locals("active_role", role)
			if active != nil {
				c.Locals("active_org_id", *active)
			}
			return c.Next()
		}, g, func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
		resp, err := app.Test(httptest.NewRequest("GET", "/organizations/"+target+"/classes", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}

	cases := []struct {
		name   string
		user   uuid.UUID
		role   string
		active *uuid.UUID
		target string
		want   int
	}{
		{"XemLop_ActiveA_TargetA", viewer, "XEM_LOP", &orgA, orgA.String(), fiber.StatusOK},
		{"QuanLyLop_ActiveA_TargetA", manager, "QUAN_LY_LOP", &orgA, orgA.String(), fiber.StatusOK},
		{"XemLop_TargetB_KhongVaiO_B", viewer, "XEM_LOP", &orgB, orgB.String(), fiber.StatusForbidden},
		{"XemLop_ActiveB_TargetA_LechToChuc", viewer, "XEM_LOP", &orgB, orgA.String(), fiber.StatusForbidden},
		{"XemLop_KhongActiveOrg", viewer, "XEM_LOP", nil, orgA.String(), fiber.StatusForbidden},
		{"KeToan_KhongQuyenLop", accountant, "ORG_ACCOUNTANT", &orgA, orgA.String(), fiber.StatusForbidden},
		{"ChiORG_MEMBERS_MANAGE_KhongQua", legacyMembers, "QUAN_LY_THANH_VIEN", &orgA, orgA.String(), fiber.StatusForbidden},
		{"SystemORG_OWNER_KhongOrgRole", sysOwner, "ORG_OWNER", &orgA, orgA.String(), fiber.StatusForbidden},
		{"Admin_VaiAdmin_ToChucBatKy", admin, "SYSTEM_ADMIN", nil, orgB.String(), fiber.StatusOK},
		{"Admin_VaiStudent", admin, "STUDENT", nil, orgB.String(), fiber.StatusForbidden},
		{"ChuaDangNhap", uuid.Nil, "", nil, orgA.String(), fiber.StatusUnauthorized},
		{"ThamSoKhongPhaiUUID", viewer, "XEM_LOP", &orgA, "abc", fiber.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := status(gate, tc.user, tc.role, tc.active, tc.target); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}

	// Không truyền quyền nào: không ai qua, kể cả admin (thất bại đóng).
	empty := pc.RequireOrgAnyPermission("organization_id")
	if got := status(empty, admin, "SYSTEM_ADMIN", nil, orgA.String()); got != fiber.StatusForbidden {
		t.Fatalf("không có quyền nào, admin: status = %d, want 403", got)
	}
	if got := status(empty, viewer, "XEM_LOP", &orgA, orgA.String()); got != fiber.StatusForbidden {
		t.Fatalf("không có quyền nào, người xem lớp: status = %d, want 403", got)
	}
	// RequireOrgPermission là trường hợp một quyền của cùng luật.
	if got := status(pc.RequireOrgPermission("organization_id", "ORG_CLASSES_MANAGE"), viewer, "XEM_LOP", &orgA, orgA.String()); got != fiber.StatusForbidden {
		t.Fatalf("RequireOrgPermission ORG_CLASSES_MANAGE với người chỉ xem: status = %d, want 403", got)
	}
	if got := status(pc.RequireOrgPermission("organization_id", "ORG_CLASSES_MANAGE"), manager, "QUAN_LY_LOP", &orgA, orgA.String()); got != fiber.StatusOK {
		t.Fatalf("RequireOrgPermission ORG_CLASSES_MANAGE với người quản lý lớp: status = %d, want 200", got)
	}
}

// HasAnyOrgRolePermission: any-of trên org role active của ĐÚNG tổ chức; system role không tính; không truyền quyền: false.
func TestHasAnyOrgRolePermission(t *testing.T) {
	roles := loadSeedRoles(t)
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	orgA, orgB := uuid.New(), uuid.New()
	orgRoles, userOrgRoles := &arOrgRoles{}, &arUserOrgRoles{}
	pc := NewPermissionChecker(users, &arSystemRoles{byName: roles}, userOrgRoles, orgRoles)
	viewer := uuid.New()
	userOrgRoles.grant(viewer, orgA, orgRoles.add("XEM_LOP", "ORG_CLASSES_VIEW"))
	sysOwner := uuid.New()
	users.held[sysOwner] = []uuid.UUID{roles["ORG_OWNER"].id}

	cases := []struct {
		name  string
		user  uuid.UUID
		org   uuid.UUID
		perms []string
		want  bool
	}{
		{"một trong các quyền", viewer, orgA, []string{"ORG_CLASSES_MANAGE", "ORG_CLASSES_VIEW"}, true},
		{"không có quyền nào", viewer, orgA, []string{"ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE"}, false},
		{"tổ chức khác", viewer, orgB, []string{"ORG_CLASSES_VIEW"}, false},
		{"không truyền quyền", viewer, orgA, nil, false},
		{"system ORG_OWNER không có org role", sysOwner, orgA, []string{"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE"}, false},
	}
	for _, tc := range cases {
		got, err := pc.HasAnyOrgRolePermission(t.Context(), tc.user, tc.org, tc.perms...)
		if err != nil || got != tc.want {
			t.Errorf("%s: = %v err=%v, muốn %v", tc.name, got, err, tc.want)
		}
	}
}
