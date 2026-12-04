package router

// GD0 B0a (review bảo mật, Postgres + route thật): ORG_ADMIN nay có đủ 30 quyền tổ chức nên các việc chỉ chủ tổ chức / quản trị
// hệ thống được làm phải được chặn ở route:
//   - DELETE /api/organizations/:id chỉ quản trị hệ thống; PUT /api/organizations/:id cần ORG_PROFILE_MANAGE;
//   - gán/gỡ vai ORG_OWNER qua API thành viên chỉ quản trị hệ thống (403 USE_OWNERSHIP_TRANSFER);
//   - gỡ chủ tổ chức cuối cùng của tổ chức còn hoạt động: 409 LAST_ORG_OWNER, kể cả quản trị hệ thống;
//   - tổ chức không còn hoạt động (status khác active) không cấp quyền tổ chức.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"study.com/v1/data"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

type gd0RouteEnv struct {
	t    *testing.T
	db   *gorm.DB
	app  *fiber.App
	cfg  *config.Config
	rdb  *redis.Client
	orgA model.Organization
}

func (e *gd0RouteEnv) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *gd0RouteEnv) user(name string) model.User {
	e.t.Helper()
	u := model.User{Email: name + "-" + uuid.NewString()[:6] + "@40study.test", PasswordHash: "x", UserName: name + uuid.NewString()[:6], IsActive: true}
	e.must(e.db.Create(&u).Error)
	e.must(e.rdb.Set(context.Background(), constants.KeyUserVersion(u.ID.String()), 1, 0).Err())
	return u
}

func (e *gd0RouteEnv) role(org model.Organization, name string) model.Role {
	e.t.Helper()
	var r model.Role
	e.must(e.db.Where("organization_id = ? AND name = ?", org.ID, name).First(&r).Error)
	return r
}

func (e *gd0RouteEnv) grant(u model.User, org model.Organization, r model.Role) model.UserOrganizationRole {
	e.t.Helper()
	uor := model.UserOrganizationRole{UserID: u.ID, RoleID: r.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive}
	e.must(e.db.Create(&uor).Error)
	return uor
}

func (e *gd0RouteEnv) token(u model.User, role string, org *uuid.UUID) string {
	e.t.Helper()
	tok, _, err := utils.GenerateTokens(e.cfg, u.ID, uuid.New(), role, org, 1)
	e.must(err)
	return tok
}

func (e *gd0RouteEnv) do(tok, method, path, body string) (int, string) {
	e.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := e.app.Test(req, -1)
	e.must(err)
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func gd0Code(raw string) string {
	var b struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal([]byte(raw), &b)
	return b.Code
}

func newGD0RouteEnv(t *testing.T) *gd0RouteEnv {
	t.Helper()
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	e := &gd0RouteEnv{t: t, db: db, rdb: rdb,
		cfg: &config.Config{JWTSecret: "gd0-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}}

	// Bảng permissions như sau SeedAll: đủ quyền tổ chức + quyền admin.
	var all []model.Permission
	for _, n := range append(data.OrgPermissionNames(), "SYSTEM_SETTINGS_MANAGE") {
		p := model.Permission{Name: n}
		e.must(db.Create(&p).Error)
		all = append(all, p)
	}
	adminSys := model.SystemRole{Name: "SYSTEM_ADMIN", Status: "active"}
	e.must(db.Create(&adminSys).Error)
	for _, p := range all { // seeder mở rộng "*" thành mọi quyền
		e.must(db.Create(&model.SystemRolePermission{SystemRoleID: adminSys.ID, PermissionID: p.ID}).Error)
	}

	orgRepo := repository.NewOrganizationRepository(db)
	roleRepo := repository.NewRoleRepository(db)
	uorRepo := repository.NewUserOrganizationRoleRepository(db)
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db), uorRepo, roleRepo)
	pc.SetOrgStatusReader(orgRepo)
	uorSvc := service.NewUserOrganizationRoleService(uorRepo, repository.NewUserRepository(db), roleRepo, orgRepo, nil)

	e.app = fiber.New()
	api := e.app.Group("/api")
	SetupOrganizationRoutes(api, e.cfg, handler.NewOrganizationHandler(service.NewOrganizationService(orgRepo)), rdb, pc, &auditSpyRouter{})
	SetupUserOrganizationRoleRoutes(api, e.cfg, handler.NewUserOrganizationRoleHandler(uorSvc, pc), rdb, pc, &auditSpyRouter{})

	e.orgA = model.Organization{Name: "GD0 route " + uuid.NewString()[:6]}
	e.must(db.Create(&e.orgA).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	_ = adminSys
	return e
}

func TestGD0Route_OrgAdminKhongXoaToChucKhongTraoQuyenChu(t *testing.T) {
	e := newGD0RouteEnv(t)
	a := e.orgA
	owner, orgAdmin, academic, member, admin := e.user("owner"), e.user("orgadmin"), e.user("academic"), e.user("member"), e.user("admin")
	ownerRole := e.role(a, repository.OrgOwnerRoleName)
	ownerUOR := e.grant(owner, a, ownerRole)
	e.grant(orgAdmin, a, e.role(a, repository.OrgAdminRoleName))
	e.grant(academic, a, e.role(a, repository.OrgAcademicRoleName))
	e.grant(member, a, e.role(a, repository.OrgTeacherRoleName))
	var sys model.SystemRole
	e.must(e.db.Where("name = ?", "SYSTEM_ADMIN").First(&sys).Error)
	e.must(e.db.Create(&model.UserSystemRole{UserID: admin.ID, SystemRoleID: sys.ID, Status: model.UserSystemRoleStatusActive}).Error)

	ownerTok := e.token(owner, "ORG_OWNER", &a.ID)
	adminOrgTok := e.token(orgAdmin, repository.OrgAdminRoleName, &a.ID)
	academicTok := e.token(academic, repository.OrgAcademicRoleName, &a.ID)
	sysTok := e.token(admin, "SYSTEM_ADMIN", nil)
	orgPath := "/api/organizations/" + a.ID.String()

	// H1: xoá tổ chức chỉ quản trị hệ thống (kể cả hard_delete).
	for name, tok := range map[string]string{"ORG_ADMIN": adminOrgTok, "ORG_OWNER": ownerTok} {
		for _, q := range []string{"", "?hard_delete=true"} {
			if status, raw := e.do(tok, "DELETE", orgPath+q, ""); status != fiber.StatusForbidden {
				t.Errorf("%s xoá tổ chức%s: %d %s, muốn 403", name, q, status, raw)
			}
		}
	}
	// H1: sửa hồ sơ cần ORG_PROFILE_MANAGE (ORG_ADMIN có, ORG_ACADEMIC không).
	if status, raw := e.do(adminOrgTok, "PUT", orgPath, `{"description":"Mô tả mới"}`); status != fiber.StatusOK {
		t.Errorf("ORG_ADMIN sửa hồ sơ: %d %s", status, raw)
	}
	if status, raw := e.do(academicTok, "PUT", orgPath, `{"description":"x"}`); status != fiber.StatusForbidden {
		t.Errorf("ORG_ACADEMIC sửa hồ sơ: %d %s, muốn 403", status, raw)
	}

	// H2: gán/gỡ ORG_OWNER qua API thành viên.
	assign := func(tok string, u model.User) (int, string) {
		return e.do(tok, "POST", "/api/users/"+u.ID.String()+"/org-roles",
			fmt.Sprintf(`{"organization_id":%q,"role_ids":[%q]}`, a.ID, ownerRole.ID))
	}
	for name, tok := range map[string]string{"ORG_ADMIN": adminOrgTok, "ORG_OWNER": ownerTok} {
		if status, raw := assign(tok, member); status != fiber.StatusForbidden || gd0Code(raw) != "USE_OWNERSHIP_TRANSFER" {
			t.Errorf("%s gán ORG_OWNER: %d %s, muốn 403 USE_OWNERSHIP_TRANSFER", name, status, raw)
		}
	}
	revokePath := "/api/users/" + owner.ID.String() + "/org-roles/" + ownerUOR.ID.String()
	if status, raw := e.do(adminOrgTok, "DELETE", revokePath, ""); status != fiber.StatusForbidden || gd0Code(raw) != "USE_OWNERSHIP_TRANSFER" {
		t.Errorf("ORG_ADMIN gỡ ORG_OWNER: %d %s, muốn 403 USE_OWNERSHIP_TRANSFER", status, raw)
	}
	// Chủ cuối cùng: admin cũng không gỡ được.
	if status, raw := e.do(sysTok, "DELETE", revokePath, ""); status != fiber.StatusConflict || gd0Code(raw) != "LAST_ORG_OWNER" {
		t.Errorf("admin gỡ chủ cuối cùng: %d %s, muốn 409 LAST_ORG_OWNER", status, raw)
	}
	// Admin trao ORG_OWNER cho người khác rồi gỡ chủ cũ: được.
	if status, raw := assign(sysTok, member); status != fiber.StatusOK && status != fiber.StatusCreated {
		t.Fatalf("admin gán ORG_OWNER: %d %s", status, raw)
	}
	if status, raw := e.do(sysTok, "DELETE", revokePath, ""); status != fiber.StatusOK {
		t.Errorf("admin gỡ chủ cũ khi còn chủ khác: %d %s", status, raw)
	}

	// L1: tổ chức không còn hoạt động không cấp quyền tổ chức; admin không bị ảnh hưởng.
	membersPath := orgPath + "/members"
	if status, raw := e.do(adminOrgTok, "GET", membersPath, ""); status != fiber.StatusOK {
		t.Fatalf("ORG_ADMIN xem thành viên (tổ chức hoạt động): %d %s", status, raw)
	}
	e.must(e.db.Model(&model.Organization{}).Where("id = ?", a.ID).Update("status", "inactive").Error)
	if status, raw := e.do(adminOrgTok, "GET", membersPath, ""); status != fiber.StatusForbidden {
		t.Errorf("tổ chức inactive: %d %s, muốn 403", status, raw)
	}
	if status, raw := e.do(sysTok, "GET", membersPath, ""); status != fiber.StatusOK {
		t.Errorf("admin ở tổ chức inactive: %d %s", status, raw)
	}

	// Admin xoá tổ chức: được.
	if status, raw := e.do(sysTok, "DELETE", orgPath, ""); status != fiber.StatusOK {
		t.Errorf("admin xoá tổ chức: %d %s", status, raw)
	}
}
