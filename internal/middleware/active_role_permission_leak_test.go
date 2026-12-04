package middleware

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/data"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Lỗi rò quyền theo active_role: token active_role=STUDENT của tài khoản vừa giữ TEACHER vẫn qua cổng quyền
// giáo viên vì resolvePermissions gộp MỌI system role. Test này dựng PermissionChecker với repo giả, quyền của
// từng system role đọc thẳng từ data/roles.json (SSOT của seeder) để bám đúng dữ liệu thật.

type arRole struct {
	id    uuid.UUID
	perms []string
}

// arSystemRoles: SystemRoleRepositoryInterface giả — chỉ 2 method PermissionChecker dùng.
type arSystemRoles struct {
	repository.SystemRoleRepositoryInterface
	byName map[string]arRole
}

func (f *arSystemRoles) GetSystemRoleByName(_ context.Context, name string) (*model.SystemRole, error) {
	r, ok := f.byName[name]
	if !ok {
		return nil, nil
	}
	sr := &model.SystemRole{Name: name, Status: "active"}
	sr.ID = r.id
	return sr, nil
}

func (f *arSystemRoles) GetPermissionsBySystemRoleID(_ context.Context, id uuid.UUID) ([]model.Permission, error) {
	for _, r := range f.byName {
		if r.id == id {
			out := make([]model.Permission, 0, len(r.perms))
			for _, p := range r.perms {
				out = append(out, model.Permission{Name: p})
			}
			return out, nil
		}
	}
	return nil, nil
}

// arUserRoles: user -> các system role ACTIVE đang giữ.
type arUserRoles struct {
	repository.UserSystemRoleRepositoryInterface
	held map[uuid.UUID][]uuid.UUID
}

func (f *arUserRoles) FindByUserID(_ context.Context, userID uuid.UUID, status string) ([]model.UserSystemRole, error) {
	if status != model.UserSystemRoleStatusActive {
		return nil, nil
	}
	var out []model.UserSystemRole
	for _, id := range f.held[userID] {
		out = append(out, model.UserSystemRole{UserID: userID, SystemRoleID: id, Status: status})
	}
	return out, nil
}

// arUserOrgRoles/arOrgRoles: org role ACTIVE theo (user, tổ chức); mỗi org role có tên và quyền riêng.
type arOrgKey struct{ userID, orgID uuid.UUID }

type arUserOrgRoles struct {
	repository.UserOrganizationRoleRepositoryInterface
	held map[arOrgKey][]uuid.UUID
}

func (f *arUserOrgRoles) grant(userID, orgID, roleID uuid.UUID) {
	if f.held == nil {
		f.held = map[arOrgKey][]uuid.UUID{}
	}
	k := arOrgKey{userID, orgID}
	f.held[k] = append(f.held[k], roleID)
}

func (f *arUserOrgRoles) FindByUserAndOrganization(_ context.Context, userID, orgID uuid.UUID, _ string) ([]model.UserOrganizationRole, error) {
	var out []model.UserOrganizationRole
	for _, roleID := range f.held[arOrgKey{userID, orgID}] {
		out = append(out, model.UserOrganizationRole{UserID: userID, OrganizationID: orgID, RoleID: roleID, Status: model.UserOrgRoleStatusActive})
	}
	return out, nil
}

type arOrgRole struct {
	name  string
	perms []string
}

type arOrgRoles struct {
	repository.RoleRepositoryInterface
	roles map[uuid.UUID]arOrgRole
}

func (f *arOrgRoles) add(name string, perms ...string) uuid.UUID {
	if f.roles == nil {
		f.roles = map[uuid.UUID]arOrgRole{}
	}
	id := uuid.New()
	f.roles[id] = arOrgRole{name: name, perms: perms}
	return id
}

func (f *arOrgRoles) GetRoleByID(_ context.Context, id uuid.UUID) (*model.Role, error) {
	r, ok := f.roles[id]
	if !ok {
		return nil, nil
	}
	out := &model.Role{Name: r.name, Status: model.RoleStatusActive}
	out.ID = id
	return out, nil
}

func (f *arOrgRoles) GetPermissionsByRoleID(_ context.Context, id uuid.UUID) ([]model.Permission, error) {
	var out []model.Permission
	for _, p := range f.roles[id].perms {
		out = append(out, model.Permission{Name: p})
	}
	return out, nil
}

// loadSeedRoles đọc data/roles.json; "*" giữ nguyên (fallback wildcard của hasAllPermissions).
func loadSeedRoles(t *testing.T) map[string]arRole {
	t.Helper()
	raw, err := os.ReadFile("../../data/roles.json")
	if err != nil {
		t.Fatalf("đọc data/roles.json: %v", err)
	}
	var seed []struct {
		Role        string   `json:"role"`
		Permissions []string `json:"permissions"`
	}
	if err := json.Unmarshal(raw, &seed); err != nil {
		t.Fatalf("parse data/roles.json: %v", err)
	}
	out := make(map[string]arRole, len(seed))
	for _, r := range seed {
		out[r.Role] = arRole{id: uuid.New(), perms: r.Permissions}
	}
	for _, need := range []string{"STUDENT", "TEACHER", "SYSTEM_ADMIN", "PARENT"} {
		if _, ok := out[need]; !ok {
			t.Fatalf("data/roles.json thiếu role %s", need)
		}
	}
	return out
}

type arEnv struct {
	pc    *PermissionChecker
	roles map[string]arRole
	users *arUserRoles
}

func newAREnv(t *testing.T) *arEnv {
	roles := loadSeedRoles(t)
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	return &arEnv{pc: NewPermissionChecker(users, &arSystemRoles{byName: roles}, nil, nil), roles: roles, users: users}
}

func (e *arEnv) user(roleNames ...string) uuid.UUID {
	id := uuid.New()
	for _, n := range roleNames {
		e.users.held[id] = append(e.users.held[id], e.roles[n].id)
	}
	return id
}

// gateStatus mô phỏng AuthMiddleware (gắn user_id/active_role/active_org_id) rồi chạy RequirePermissions(perm).
func gateStatus(t *testing.T, gate fiber.Handler, userID uuid.UUID, activeRole string, activeOrgID *uuid.UUID, path string) int {
	t.Helper()
	app := fiber.New()
	app.Get("/*", func(c *fiber.Ctx) error {
		c.Locals("user_id", userID)
		c.Locals("active_role", activeRole)
		if activeOrgID != nil {
			c.Locals("active_org_id", *activeOrgID)
		}
		return c.Next()
	}, gate, func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	resp, err := app.Test(httptest.NewRequest("GET", path, nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

var teacherGatedPerms = []string{"COURSES_CREATE", "COURSES_UPDATE_OWN", "LESSONS_MANAGE", "CONTESTS_MANAGE_OWN"}

func TestActiveRolePermission_TeacherGates(t *testing.T) {
	e := newAREnv(t)
	studentOnly := e.user("STUDENT")
	dual := e.user("STUDENT", "TEACHER")
	admin := e.user("SYSTEM_ADMIN", "STUDENT")
	revoked := e.user("STUDENT") // token cũ còn active_role=TEACHER nhưng vai TEACHER đã bị thu hồi

	cases := []struct {
		name       string
		userID     uuid.UUID
		activeRole string
		want       int
	}{
		{"StudentOnly_Denied", studentOnly, "STUDENT", fiber.StatusForbidden},
		{"DualRole_ActiveTeacher_Allowed", dual, "TEACHER", fiber.StatusOK},
		{"DualRole_ActiveStudent_ShouldBeDenied", dual, "STUDENT", fiber.StatusForbidden},
		{"DualRole_EmptyActiveRole_Denied", dual, "", fiber.StatusForbidden},
		{"DualRole_UnknownActiveRole_Denied", dual, "Giáo viên trung tâm", fiber.StatusForbidden},
		{"RevokedTeacher_StaleClaim_Denied", revoked, "TEACHER", fiber.StatusForbidden},
		{"Admin_ActiveAdmin_Allowed", admin, "SYSTEM_ADMIN", fiber.StatusOK},
		{"Admin_ActiveStudent_Denied", admin, "STUDENT", fiber.StatusForbidden},
	}
	for _, perm := range teacherGatedPerms {
		for _, tc := range cases {
			t.Run(perm+"/"+tc.name, func(t *testing.T) {
				if got := gateStatus(t, e.pc.RequirePermissions(perm), tc.userID, tc.activeRole, nil, "/x"); got != tc.want {
					t.Fatalf("status = %d, want %d", got, tc.want)
				}
				ok, err := e.pc.HasPermission(context.Background(), tc.userID, tc.activeRole, nil, perm)
				if err != nil {
					t.Fatal(err)
				}
				if ok != (tc.want == fiber.StatusOK) {
					t.Fatalf("HasPermission = %v, lệch với cổng middleware (want status %d)", ok, tc.want)
				}
			})
		}
	}

	// RequireAnyPermission cùng luật.
	if got := gateStatus(t, e.pc.RequireAnyPermission(teacherGatedPerms...), dual, "STUDENT", nil, "/x"); got != fiber.StatusForbidden {
		t.Fatalf("RequireAnyPermission với active_role=STUDENT: status = %d, want 403", got)
	}
}

// GET /auth/me/permissions phải trả đúng tập quyền cổng đang áp dụng: chỉ của vai đang chọn.
func TestActiveRolePermission_MyPermissionsFollowsActiveRole(t *testing.T) {
	e := newAREnv(t)
	dual := e.user("STUDENT", "TEACHER")
	get := func(role string) []string {
		app := fiber.New()
		app.Get("/me/permissions", func(c *fiber.Ctx) error {
			c.Locals("user_id", dual)
			c.Locals("active_role", role)
			return c.Next()
		}, e.pc.MyPermissions)
		resp, err := app.Test(httptest.NewRequest("GET", "/me/permissions", nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		var parsed struct {
			Data struct {
				Permissions []string `json:"permissions"`
			} `json:"data"`
		}
		_ = json.Unmarshal(body, &parsed)
		return parsed.Data.Permissions
	}
	teacher := append([]string(nil), e.roles["TEACHER"].perms...)
	sort.Strings(teacher)
	if got := get("TEACHER"); !reflect.DeepEqual(got, teacher) {
		t.Fatalf("active_role=TEACHER: %v, want %v", got, teacher)
	}
	if got := get("STUDENT"); len(got) != 0 {
		t.Fatalf("active_role=STUDENT không được mang quyền giáo viên: %v", got)
	}
}

// Org role theo active_org_id vẫn cộng như cũ (kể cả khi active_role là tên org role), nhưng không kéo theo
// quyền system role không được chọn. RequireOrgPermission: quyền org qua system role chỉ tính khi vai đó đang chọn.
func TestActiveRolePermission_OrgRolesStillApply(t *testing.T) {
	roles := loadSeedRoles(t)
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	owner, admin := uuid.New(), uuid.New()
	users.held[owner] = []uuid.UUID{roles["STUDENT"].id, roles["TEACHER"].id}
	users.held[admin] = []uuid.UUID{roles["SYSTEM_ADMIN"].id, roles["STUDENT"].id}
	orgID, otherOrg := uuid.New(), uuid.New()
	orgRoles, userOrgRoles := &arOrgRoles{}, &arUserOrgRoles{}
	userOrgRoles.grant(owner, orgID, orgRoles.add("Quản lý trung tâm", "ORG_MEMBERS_MANAGE"))
	pc := NewPermissionChecker(users, &arSystemRoles{byName: roles}, userOrgRoles, orgRoles)

	gate := pc.RequirePermissions("ORG_MEMBERS_MANAGE")
	if got := gateStatus(t, gate, owner, "Quản lý trung tâm", &orgID, "/x"); got != fiber.StatusOK {
		t.Fatalf("org role trong active_org_id: status = %d, want 200", got)
	}
	if got := gateStatus(t, pc.RequirePermissions("COURSES_CREATE"), owner, "Quản lý trung tâm", &orgID, "/x"); got != fiber.StatusForbidden {
		t.Fatalf("org role TUỲ CHỈNH không được kéo theo COURSES_CREATE của system role TEACHER: status = %d", got)
	}

	orgGate := pc.RequireOrgPermission("id", "ORG_MEMBERS_MANAGE")
	mount := func(userID uuid.UUID, role string, active *uuid.UUID, target uuid.UUID) int {
		app := fiber.New()
		app.Get("/orgs/:id", func(c *fiber.Ctx) error {
			c.Locals("user_id", userID)
			c.Locals("active_role", role)
			if active != nil {
				c.Locals("active_org_id", *active)
			}
			return c.Next()
		}, orgGate, func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
		resp, err := app.Test(httptest.NewRequest("GET", "/orgs/"+target.String(), nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
	if got := mount(admin, "SYSTEM_ADMIN", nil, otherOrg); got != fiber.StatusOK {
		t.Fatalf("SYSTEM_ADMIN đang chọn vai admin sửa tổ chức bất kỳ: status = %d, want 200", got)
	}
	if got := mount(admin, "STUDENT", nil, otherOrg); got != fiber.StatusForbidden {
		t.Fatalf("admin đang ở vai STUDENT không được dùng quyền admin trên tổ chức: status = %d, want 403", got)
	}
	if got := mount(owner, "Quản lý trung tâm", &orgID, otherOrg); got != fiber.StatusForbidden {
		t.Fatalf("quyền org của tổ chức A không áp lên tổ chức B: status = %d, want 403", got)
	}
}

// Chủ tổ chức / giảng viên tổ chức (04/12/2026): đã là chủ tổ chức thì dùng được mọi quyền system role mình đang giữ
// (vd TEACHER) mà không phải đổi vai; ORG_TEACHER mang quyền system TEACHER nếu đang giữ TEACHER. ORG_STUDENT, org role
// tuỳ chỉnh và vai học viên vẫn bị chặn như lỗi gốc; claim không còn được giữ trong DB cũng bị chặn.
func TestActiveRolePermission_OrgOwnerAndOrgTeacher(t *testing.T) {
	roles := loadSeedRoles(t)
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	orgRoles, userOrgRoles := &arOrgRoles{}, &arUserOrgRoles{}
	pc := NewPermissionChecker(users, &arSystemRoles{byName: roles}, userOrgRoles, orgRoles)
	orgA, orgB := uuid.New(), uuid.New()
	ownerRole := orgRoles.add("ORG_OWNER", "ORG_MEMBERS_MANAGE", "ORG_ROLES_MANAGE")
	teacherRole := orgRoles.add("ORG_TEACHER")
	studentRole := orgRoles.add("ORG_STUDENT")
	customRole := orgRoles.add("Giáo viên part-time")
	user := func(system []string, org uuid.UUID, orgRoleIDs ...uuid.UUID) uuid.UUID {
		id := uuid.New()
		for _, n := range system {
			users.held[id] = append(users.held[id], roles[n].id)
		}
		for _, r := range orgRoleIDs {
			userOrgRoles.grant(id, org, r)
		}
		return id
	}
	owner := user([]string{"STUDENT", "TEACHER"}, orgA, ownerRole)
	systemOwner := user([]string{"ORG_OWNER", "TEACHER"}, orgA)
	orgTeacher := user([]string{"STUDENT", "TEACHER"}, orgA, teacherRole)
	orgTeacherNoSys := user([]string{"STUDENT"}, orgA, teacherRole)
	orgStudent := user([]string{"STUDENT", "TEACHER"}, orgA, studentRole)
	custom := user([]string{"TEACHER"}, orgA, customRole)
	dual := user([]string{"STUDENT", "TEACHER"}, orgA)

	cases := []struct {
		name   string
		userID uuid.UUID
		role   string
		org    *uuid.UUID
		perms  []string
		want   int
	}{
		{"ChuToChuc_OrgRole_QuaQuyenGiaoVien", owner, "ORG_OWNER", &orgA, []string{"COURSES_CREATE", "LESSONS_MANAGE", "CONTESTS_MANAGE_OWN", "ORG_MEMBERS_MANAGE"}, fiber.StatusOK},
		{"ChuToChuc_SystemRole_QuaQuyenGiaoVien", systemOwner, "ORG_OWNER", nil, []string{"COURSES_CREATE", "LESSONS_MANAGE", "CONTESTS_MANAGE_OWN"}, fiber.StatusOK},
		{"ClaimORG_OWNER_O_ToChucKhongSoHuu_BiChan", owner, "ORG_OWNER", &orgB, []string{"COURSES_CREATE"}, fiber.StatusForbidden},
		{"ClaimORG_OWNER_KhongCoToChuc_BiChan", owner, "ORG_OWNER", nil, []string{"COURSES_CREATE"}, fiber.StatusForbidden},
		{"OrgTeacher_GiuTEACHER_QuaCOURSES_CREATE", orgTeacher, "ORG_TEACHER", &orgA, []string{"COURSES_CREATE", "LESSONS_MANAGE"}, fiber.StatusOK},
		{"OrgTeacher_KhongGiuTEACHER_BiChan", orgTeacherNoSys, "ORG_TEACHER", &orgA, []string{"COURSES_CREATE"}, fiber.StatusForbidden},
		{"OrgTeacher_SaiToChuc_BiChan", orgTeacher, "ORG_TEACHER", &orgB, []string{"COURSES_CREATE"}, fiber.StatusForbidden},
		{"OrgStudent_GiuTEACHER_BiChan", orgStudent, "ORG_STUDENT", &orgA, []string{"COURSES_CREATE", "CONTESTS_MANAGE_OWN"}, fiber.StatusForbidden},
		{"OrgRoleTuyChinh_GiuTEACHER_BiChan", custom, "Giáo viên part-time", &orgA, []string{"COURSES_CREATE"}, fiber.StatusForbidden},
		{"DualRole_ActiveStudent_VanBiChan", dual, "STUDENT", &orgA, []string{"COURSES_CREATE", "LESSONS_MANAGE", "CONTESTS_MANAGE_OWN"}, fiber.StatusForbidden},
	}
	for _, tc := range cases {
		for _, perm := range tc.perms {
			t.Run(tc.name+"/"+perm, func(t *testing.T) {
				if got := gateStatus(t, pc.RequirePermissions(perm), tc.userID, tc.role, tc.org, "/x"); got != tc.want {
					t.Fatalf("status = %d, want %d", got, tc.want)
				}
			})
		}
	}
}

// GD0: RequireOrgPermission không còn cho qua theo quyền tổ chức đến từ SYSTEM role. System role ORG_OWNER (data/roles.json
// mang sẵn quyền tổ chức) không gắn với tổ chức nào nên không qua ở bất kỳ tổ chức nào nếu không có org role ở đó; chỉ
// quản trị hệ thống (vai đang chọn mang SYSTEM_SETTINGS_MANAGE) được bỏ qua kiểm tổ chức.
func TestRequireOrgPermission_SystemORG_OWNERKhongQuaMoiToChuc(t *testing.T) {
	roles := loadSeedRoles(t)
	if len(roles["ORG_OWNER"].perms) == 0 {
		t.Fatal("data/roles.json: system role ORG_OWNER không còn quyền tổ chức, test không còn ý nghĩa")
	}
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	orgA, orgB := uuid.New(), uuid.New()
	orgRoles, userOrgRoles := &arOrgRoles{}, &arUserOrgRoles{}
	pc := NewPermissionChecker(users, &arSystemRoles{byName: roles}, userOrgRoles, orgRoles)

	sysOwner := uuid.New()
	users.held[sysOwner] = []uuid.UUID{roles["ORG_OWNER"].id}
	both := uuid.New() // system ORG_OWNER + org role ORG_OWNER ở orgA
	users.held[both] = []uuid.UUID{roles["ORG_OWNER"].id}
	userOrgRoles.grant(both, orgA, orgRoles.add("ORG_OWNER", "ORG_MEMBERS_MANAGE"))
	admin := uuid.New()
	users.held[admin] = []uuid.UUID{roles["SYSTEM_ADMIN"].id}

	gate := pc.RequireOrgPermission("id", "ORG_MEMBERS_MANAGE")
	mount := func(userID uuid.UUID, role string, active *uuid.UUID, target uuid.UUID) int {
		app := fiber.New()
		app.Get("/orgs/:id", func(c *fiber.Ctx) error {
			c.Locals("user_id", userID)
			c.Locals("active_role", role)
			if active != nil {
				c.Locals("active_org_id", *active)
			}
			return c.Next()
		}, gate, func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
		resp, err := app.Test(httptest.NewRequest("GET", "/orgs/"+target.String(), nil), -1)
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
		target uuid.UUID
		want   int
	}{
		{"SystemOwner_KhongActiveOrg", sysOwner, "ORG_OWNER", nil, orgB, fiber.StatusForbidden},
		{"SystemOwner_ActiveDungToChuc", sysOwner, "ORG_OWNER", &orgB, orgB, fiber.StatusForbidden},
		{"Both_ToChucCoOrgRole", both, "ORG_OWNER", &orgA, orgA, fiber.StatusOK},
		{"Both_ToChucKhac", both, "ORG_OWNER", &orgB, orgB, fiber.StatusForbidden},
		{"Admin", admin, "SYSTEM_ADMIN", nil, orgB, fiber.StatusOK},
	}
	for _, tc := range cases {
		if got := mount(tc.user, tc.role, tc.active, tc.target); got != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.name, got, tc.want)
		}
	}
}

// GD0 (review web): GET /auth/me/permissions không báo quyền ORG_* chỉ đến từ system role (system role ORG_OWNER không gắn tổ
// chức nào) cho người không phải admin; quyền tổ chức chỉ đến từ org role của active_org_id. Admin giữ nguyên.
func TestMyPermissions_KhongBaoQuyenToChucTuSystemRole(t *testing.T) {
	roles := loadSeedRoles(t)
	users := &arUserRoles{held: map[uuid.UUID][]uuid.UUID{}}
	orgA := uuid.New()
	orgRoles, userOrgRoles := &arOrgRoles{}, &arUserOrgRoles{}
	pc := NewPermissionChecker(users, &arSystemRoles{byName: roles}, userOrgRoles, orgRoles)

	sysOwner := uuid.New()
	users.held[sysOwner] = []uuid.UUID{roles["ORG_OWNER"].id, roles["TEACHER"].id}
	realOwner := uuid.New()
	users.held[realOwner] = []uuid.UUID{roles["ORG_OWNER"].id}
	userOrgRoles.grant(realOwner, orgA, orgRoles.add("ORG_OWNER", "ORG_MEMBERS_MANAGE"))

	for _, tc := range []struct {
		name    string
		user    uuid.UUID
		org     *uuid.UUID
		wantOrg []string
	}{
		{"SystemOwner_KhongToChuc", sysOwner, nil, nil},
		{"SystemOwner_ToChucKhongCoOrgRole", sysOwner, &orgA, nil},
		{"OwnerThat_ToChucCoOrgRole", realOwner, &orgA, []string{"ORG_MEMBERS_MANAGE"}},
	} {
		got, err := pc.GrantedPermissions(context.Background(), tc.user, "ORG_OWNER", tc.org)
		if err != nil {
			t.Fatal(err)
		}
		var org []string
		for _, p := range got {
			if data.IsOrgPermission(p) {
				org = append(org, p)
			}
		}
		if !reflect.DeepEqual(org, tc.wantOrg) {
			t.Errorf("%s: quyền tổ chức %v, muốn %v", tc.name, org, tc.wantOrg)
		}
		if tc.user == sysOwner {
			has := false
			for _, p := range got {
				has = has || p == "COURSES_CREATE"
			}
			if !has {
				t.Errorf("%s: mất quyền giảng viên (system role) %v", tc.name, got)
			}
		}
	}
	// Admin: vẫn mọi quyền (wildcard).
	admin := uuid.New()
	users.held[admin] = []uuid.UUID{roles["SYSTEM_ADMIN"].id}
	if ok, err := pc.HasPermission(context.Background(), admin, "SYSTEM_ADMIN", nil, "ORG_ROLES_MANAGE"); err != nil || !ok {
		t.Errorf("admin mất ORG_ROLES_MANAGE: ok=%v err=%v", ok, err)
	}
}
