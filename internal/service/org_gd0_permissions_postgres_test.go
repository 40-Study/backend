package service

// GD0 B0a (Postgres thật, schema tạm): danh mục 30 quyền tổ chức, vai mặc định ORG_ADMIN/ORG_ACADEMIC/ORG_ACCOUNTANT,
// backfill idempotent (org_role_permission_seeds), bước tương thích ORG_MEMBERS_MANAGE, khoá vai ORG_OWNER và
// RequireOrgPermission không còn cho system role ORG_OWNER qua ở mọi tổ chức.
//
// Bỏ bước cấp quyền cho vai đã có thì ca "tổ chức cũ 7 quyền" ĐỎ; bỏ dấu seeds thì ca "gỡ tay được tôn trọng" ĐỎ; bỏ dấu
// compat_exempt ở RoleRepository thì ca "vai tạo bằng bản mới" ĐỎ; bỏ requireOrgOwnerRoleUnlocked thì ca khoá vai ĐỎ; trả
// lại nhánh "quyền đến từ system role" ở RequireOrgPermission thì ca system ORG_OWNER ĐỎ.

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"sort"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/data"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// Bảy quyền tổ chức có trước GD0 (data/permissions/org_owner_permissions.json cũ).
var gd0OldOrgPerms = []string{
	"ORG_MEMBERS_MANAGE", "ORG_ROLES_MANAGE", "ORG_CATEGORIES_MANAGE", "COURSES_APPROVE_OWN_ORG",
	"COURSES_DELETE_ORG", "REPORTS_VIEW_ORG", "TRACKING_VIEW_ORG_STUDENTS",
}

var gd0CompatPerms = []string{
	"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE", "ORG_SCHEDULE_MANAGE", "ORG_STUDENTS_VIEW",
	"TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENT_ALERTS_MANAGE", "ORG_LEAVE_APPROVE",
}

type gd0Env struct {
	t       *testing.T
	db      *gorm.DB
	permIDs map[string]uuid.UUID
}

// newGD0Env: schema như lúc API khởi động, bảng permissions có đủ 30 quyền tổ chức (như sau SeedAll) + quyền hệ thống.
func newGD0Env(t *testing.T) *gd0Env {
	t.Helper()
	e := &gd0Env{t: t, db: isolatedAPISchema(t), permIDs: map[string]uuid.UUID{}}
	for _, name := range append(data.OrgPermissionNames(), "SYSTEM_SETTINGS_MANAGE", "COURSES_CREATE") {
		p := model.Permission{Name: name}
		mustCreate(t, e.db, &p)
		e.permIDs[name] = p.ID
	}
	return e
}

func (e *gd0Env) org() model.Organization {
	e.t.Helper()
	o := model.Organization{Name: "GD0 org " + uuid.NewString()[:8]}
	mustCreate(e.t, e.db, &o)
	return o
}

// role tạo org role thẳng DB (như bản cũ đã tạo) kèm quyền, không có dấu seeds.
func (e *gd0Env) role(org model.Organization, name string, perms ...string) model.Role {
	e.t.Helper()
	r := model.Role{Name: name, OrganizationID: &org.ID, Status: model.RoleStatusActive}
	mustCreate(e.t, e.db, &r)
	for _, p := range perms {
		mustCreate(e.t, e.db, &model.RolePermission{RoleID: r.ID, PermissionID: e.permIDs[p]})
	}
	return r
}

func (e *gd0Env) roleNamed(org model.Organization, name string) model.Role {
	e.t.Helper()
	var r model.Role
	if err := e.db.Where("organization_id = ? AND name = ?", org.ID, name).First(&r).Error; err != nil {
		e.t.Fatalf("vai %s: %v", name, err)
	}
	return r
}

func (e *gd0Env) permsOf(roleID uuid.UUID) []string {
	e.t.Helper()
	var names []string
	if err := e.db.Model(&model.Permission{}).Joins("JOIN role_permissions rp ON rp.permission_id = permissions.id").
		Where("rp.role_id = ?", roleID).Order("permissions.name").Pluck("permissions.name", &names).Error; err != nil {
		e.t.Fatal(err)
	}
	return names
}

func (e *gd0Env) user(kind string) model.User {
	e.t.Helper()
	s := uuid.NewString()[:8]
	u := model.User{Email: "qa-gd0-" + kind + "-" + s + "@40study.test", PasswordHash: "x", UserName: "qa-gd0-" + kind + "-" + s}
	mustCreate(e.t, e.db, &u)
	return u
}

func (e *gd0Env) grantOrgRole(u model.User, org model.Organization, r model.Role) {
	e.t.Helper()
	mustCreate(e.t, e.db, &model.UserOrganizationRole{UserID: u.ID, RoleID: r.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
}

type gd0Counts struct{ roles, grants, seeds int64 }

func (e *gd0Env) counts(orgs ...model.Organization) gd0Counts {
	e.t.Helper()
	ids := make([]uuid.UUID, len(orgs))
	for i, o := range orgs {
		ids[i] = o.ID
	}
	var c gd0Counts
	roleIDs := e.db.Unscoped().Model(&model.Role{}).Select("id").Where("organization_id IN ?", ids)
	e.db.Unscoped().Model(&model.Role{}).Where("organization_id IN ?", ids).Count(&c.roles)
	e.db.Model(&model.RolePermission{}).Where("role_id IN (?)", roleIDs).Count(&c.grants)
	e.db.Model(&model.OrgRolePermissionSeed{}).Where("role_id IN (?)", roleIDs).Count(&c.seeds)
	return c
}

func gd0Sorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func gd0SameSet(a, b []string) bool {
	a, b = gd0Sorted(a), gd0Sorted(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func gd0Has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestGD0_CatalogCo30QuyenToChuc(t *testing.T) {
	names := data.OrgPermissionNames()
	if len(names) != 30 {
		t.Fatalf("org_owner_permissions.json có %d quyền, muốn 30", len(names))
	}
	for _, p := range append(append([]string{}, gd0OldOrgPerms...), gd0CompatPerms...) {
		if !data.IsOrgPermission(p) {
			t.Errorf("thiếu quyền %s", p)
		}
	}
}

// Tổ chức tạo trước GD0: ORG_OWNER chỉ có 7 quyền cũ, chưa có ORG_ADMIN/ACADEMIC/ACCOUNTANT, chưa có dấu nào. Chạy
// backfill hai lần: lần đầu đủ 30 quyền + vai mới, lần hai không đổi số dòng nào.
func TestGD0_BackfillToChucCu_HaiLanNhuNhau_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	org := e.org()
	owner := e.role(org, repository.OrgOwnerRoleName, gd0OldOrgPerms...)
	e.role(org, repository.OrgTeacherRoleName)
	e.role(org, repository.OrgStudentRoleName)

	rep, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil {
		t.Fatalf("backfill lần 1: %v", err)
	}
	if rep.RolesCreated != 3 {
		t.Errorf("tạo %d vai, muốn 3 (ADMIN, ACADEMIC, ACCOUNTANT)", rep.RolesCreated)
	}
	all := data.OrgPermissionNames()
	if got := e.permsOf(owner.ID); !gd0SameSet(got, all) {
		t.Errorf("ORG_OWNER có %d quyền %v, muốn đủ 30", len(got), got)
	}
	if got := e.permsOf(e.roleNamed(org, repository.OrgAdminRoleName).ID); !gd0SameSet(got, all) {
		t.Errorf("ORG_ADMIN có %v, muốn đủ 30", got)
	}
	wantAcademic := []string{
		"ORG_DASHBOARD_VIEW", "ORG_CATEGORIES_MANAGE", "COURSES_APPROVE_OWN_ORG", "ORG_COURSES_VIEW", "ORG_COURSES_MANAGE",
		"ORG_CLASSES_VIEW", "ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE", "ORG_SCHEDULE_MANAGE", "ORG_BRANCHES_MANAGE",
		"ORG_STUDENTS_VIEW", "ORG_STUDENTS_MANAGE", "TRACKING_VIEW_ORG_STUDENTS", "ORG_STUDENT_ALERTS_MANAGE",
		"ORG_LEAVE_APPROVE", "ORG_TIMESHEETS_VIEW", "ORG_STAFF_VIEW",
	}
	if got := e.permsOf(e.roleNamed(org, repository.OrgAcademicRoleName).ID); !gd0SameSet(got, wantAcademic) {
		t.Errorf("ORG_ACADEMIC có %v, muốn %v", got, gd0Sorted(wantAcademic))
	}
	wantAccountant := []string{
		"ORG_DASHBOARD_VIEW", "ORG_FINANCE_VIEW", "ORG_PLATFORM_FEE_MANAGE", "REPORTS_VIEW_ORG", "ORG_STAFF_VIEW",
		"ORG_CONTRACTS_VIEW", "ORG_TIMESHEETS_VIEW",
	}
	if got := e.permsOf(e.roleNamed(org, repository.OrgAccountantRoleName).ID); !gd0SameSet(got, wantAccountant) {
		t.Errorf("ORG_ACCOUNTANT có %v, muốn %v", got, gd0Sorted(wantAccountant))
	}
	for _, name := range []string{repository.OrgTeacherRoleName, repository.OrgStudentRoleName} {
		if got := e.permsOf(e.roleNamed(org, name).ID); len(got) != 0 {
			t.Errorf("%s không được mang quyền quản trị: %v", name, got)
		}
	}
	first := e.counts(org)

	rep2, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil {
		t.Fatalf("backfill lần 2: %v", err)
	}
	if rep2 != (repository.OrgRolePermissionsReport{}) {
		t.Errorf("lần 2 vẫn thay đổi: %+v", rep2)
	}
	if again := e.counts(org); again != first {
		t.Errorf("số dòng lần 2 %+v khác lần 1 %+v", again, first)
	}
	if first.roles != 6 {
		t.Errorf("tổ chức có %d vai, muốn 6", first.roles)
	}
}

// Quyền người quản trị gỡ khỏi vai mặc định (có dấu) không được cấp lại, trừ ORG_OWNER luôn đủ quyền.
func TestGD0_Backfill_TonTrongGoTay_TruORG_OWNER_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	org := e.org()
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	admin := e.roleNamed(org, repository.OrgAdminRoleName)
	owner := e.roleNamed(org, repository.OrgOwnerRoleName)
	// ORG_CLASSES_VIEW cũng là quyền tương thích (ORG_ADMIN mang ORG_MEMBERS_MANAGE): bước compat cũng phải tôn trọng.
	removed := []string{"ORG_FINANCE_VIEW", "ORG_CLASSES_VIEW"}
	for _, p := range removed {
		e.db.Where("role_id = ? AND permission_id = ?", admin.ID, e.permIDs[p]).Delete(&model.RolePermission{})
	}
	e.db.Where("role_id = ? AND permission_id = ?", owner.ID, e.permIDs["ORG_AUDIT_VIEW"]).Delete(&model.RolePermission{})

	for i := 0; i < 2; i++ {
		if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
			t.Fatal(err)
		}
	}
	got := e.permsOf(admin.ID)
	for _, p := range removed {
		if gd0Has(got, p) {
			t.Errorf("ORG_ADMIN được cấp lại %s đã gỡ tay", p)
		}
	}
	if len(got) != 28 {
		t.Errorf("ORG_ADMIN có %d quyền, muốn 28", len(got))
	}
	if !gd0Has(e.permsOf(owner.ID), "ORG_AUDIT_VIEW") {
		t.Error("ORG_OWNER phải luôn đủ quyền tổ chức")
	}
}

// Bước tương thích: vai tuỳ chỉnh có từ trước mang ORG_MEMBERS_MANAGE nhận 8 quyền tách ra (một lần); vai không mang nó
// và vai tạo/sửa quyền bằng bản mới (dấu compat_exempt) thì không.
func TestGD0_Backfill_TuongThichORG_MEMBERS_MANAGE_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	org := e.org()
	legacy := e.role(org, "Quản lý lớp", "ORG_MEMBERS_MANAGE")
	plain := e.role(org, "Xem báo cáo", "REPORTS_VIEW_ORG")

	roles := NewRoleService(repository.NewRoleRepository(e.db), repository.NewPermissionRepository(e.db))
	created, err := roles.CreateRole(ctx, &org.ID, false, dto.CreateRoleDTO{Name: "Tuyển sinh", OrganizationID: org.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := roles.AddPermissionsToRole(ctx, created.ID, &org.ID, false, dto.AddPermissionsToRoleDTO{PermissionIDs: []uuid.UUID{e.permIDs["ORG_MEMBERS_MANAGE"]}}); err != nil {
		t.Fatal(err)
	}

	rep, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"ORG_MEMBERS_MANAGE"}, gd0CompatPerms...)
	if got := e.permsOf(legacy.ID); !gd0SameSet(got, want) {
		t.Errorf("vai cũ mang ORG_MEMBERS_MANAGE có %v, muốn %v", got, gd0Sorted(want))
	}
	if got := e.permsOf(plain.ID); !gd0SameSet(got, []string{"REPORTS_VIEW_ORG"}) {
		t.Errorf("vai không mang ORG_MEMBERS_MANAGE bị đổi quyền: %v", got)
	}
	if got := e.permsOf(created.ID); !gd0SameSet(got, []string{"ORG_MEMBERS_MANAGE"}) {
		t.Errorf("vai tạo bằng bản mới không được nhận quyền tương thích: %v", got)
	}
	if rep.CompatGrants != len(gd0CompatPerms) {
		t.Errorf("CompatGrants = %d, muốn %d (chỉ vai cũ)", rep.CompatGrants, len(gd0CompatPerms))
	}

	// Gỡ tay một quyền tương thích rồi chạy lại: không cấp lại.
	e.db.Where("role_id = ? AND permission_id = ?", legacy.ID, e.permIDs["ORG_LEAVE_APPROVE"]).Delete(&model.RolePermission{})
	before := e.counts(org)
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	if gd0Has(e.permsOf(legacy.ID), "ORG_LEAVE_APPROVE") {
		t.Error("quyền tương thích đã gỡ tay bị cấp lại")
	}
	if after := e.counts(org); after != before {
		t.Errorf("chạy lại đổi số dòng: %+v -> %+v", before, after)
	}
}

// Hai instance khởi động cùng lúc: không lỗi, kết quả như chạy một lần.
func TestGD0_Backfill_HaiTienTrinhCungLuc_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	orgs := []model.Organization{e.org(), e.org(), e.org()}
	for _, o := range orgs {
		e.role(o, repository.OrgOwnerRoleName, gd0OldOrgPerms...)
		e.role(o, "Quản lý", "ORG_MEMBERS_MANAGE")
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = repository.BackfillOrgRolePermissions(ctx, e.db)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("tiến trình %d: %v", i, err)
		}
	}
	got := e.counts(orgs...)
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	if again := e.counts(orgs...); again != got {
		t.Errorf("sau khi chạy song song vẫn còn thay đổi: %+v -> %+v", got, again)
	}
	if got.roles != int64(3*7) { // 6 vai mặc định + 1 vai tuỳ chỉnh mỗi tổ chức
		t.Errorf("có %d vai, muốn 21", got.roles)
	}
}

// CreateOrganization đi cùng đường code: tổ chức mới có đủ 6 vai và quyền mặc định.
func TestGD0_CreateOrganization_DuVaiMacDinh_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	creator := e.user("creator")
	created, err := NewOrganizationService(repository.NewOrganizationRepository(e.db)).
		CreateOrganization(ctx, creator.ID, dto.CreateOrganizationDTO{Name: "GD0 new " + uuid.NewString()[:6]})
	if err != nil {
		t.Fatal(err)
	}
	org := model.Organization{BaseModel: model.BaseModel{ID: created.ID}}
	for _, name := range repository.DefaultOrgRoleNames() {
		e.roleNamed(org, name)
	}
	if got := e.permsOf(e.roleNamed(org, repository.OrgOwnerRoleName).ID); len(got) != 30 {
		t.Errorf("ORG_OWNER của tổ chức mới có %d quyền, muốn 30", len(got))
	}
	if got := e.permsOf(e.roleNamed(org, repository.OrgAccountantRoleName).ID); len(got) != 7 {
		t.Errorf("ORG_ACCOUNTANT của tổ chức mới có %d quyền, muốn 7", len(got))
	}
	if rep, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil || rep != (repository.OrgRolePermissionsReport{}) {
		t.Errorf("backfill sau CreateOrganization vẫn đổi: %+v err=%v", rep, err)
	}
}

// Vai ORG_OWNER bị khoá với người trong tổ chức (kể cả ORG_ADMIN có ORG_ROLES_MANAGE); quản trị hệ thống sửa được. Vai
// khác (vd ORG_ACADEMIC) người trong tổ chức sửa được, nhưng vẫn chỉ trong quyền tổ chức.
func TestGD0_KhoaVaiORG_OWNER_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	org := e.org()
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	owner := e.roleNamed(org, repository.OrgOwnerRoleName)
	academic := e.roleNamed(org, repository.OrgAcademicRoleName)
	svc := NewRoleService(repository.NewRoleRepository(e.db), repository.NewPermissionRepository(e.db))
	audit := []uuid.UUID{e.permIDs["ORG_AUDIT_VIEW"]}
	newName, desc := "Chủ", "Mô tả mới"

	locked := map[string]func(isAdmin bool) error{
		"Rename": func(isAdmin bool) error {
			_, err := svc.UpdateRole(ctx, owner.ID, &org.ID, isAdmin, dto.UpdateRoleDTO{Name: &newName})
			return err
		},
		"RemovePermissions": func(isAdmin bool) error {
			return svc.RemovePermissionsFromRole(ctx, owner.ID, &org.ID, isAdmin, dto.RemovePermissionsFromRoleDTO{PermissionIDs: audit})
		},
		"SetPermissions": func(isAdmin bool) error {
			return svc.SetRolePermissions(ctx, owner.ID, &org.ID, isAdmin, dto.AddPermissionsToRoleDTO{PermissionIDs: audit})
		},
		"AddPermissions": func(isAdmin bool) error {
			return svc.AddPermissionsToRole(ctx, owner.ID, &org.ID, isAdmin, dto.AddPermissionsToRoleDTO{PermissionIDs: audit})
		},
		"Delete": func(isAdmin bool) error { return svc.DeleteRole(ctx, owner.ID, &org.ID, isAdmin, false) },
	}
	for name, call := range locked {
		if err := call(false); !errors.Is(err, ErrOrgOwnerRoleLocked) {
			t.Errorf("%s bởi người trong tổ chức: err = %v, muốn ErrOrgOwnerRoleLocked", name, err)
		}
	}
	if got := e.permsOf(owner.ID); len(got) != 30 {
		t.Fatalf("vai ORG_OWNER bị đổi quyền dù bị chặn: %d quyền", len(got))
	}
	// Gửi lại đúng tên cũ kèm mô tả mới: không phải đổi tên, được phép.
	ownerName := owner.Name
	if _, err := svc.UpdateRole(ctx, owner.ID, &org.ID, false, dto.UpdateRoleDTO{Name: &ownerName, Description: &desc}); err != nil {
		t.Errorf("sửa mô tả ORG_OWNER: %v", err)
	}

	// Quản trị hệ thống: gỡ được quyền của ORG_OWNER.
	if err := locked["RemovePermissions"](true); err != nil {
		t.Errorf("admin gỡ quyền ORG_OWNER: %v", err)
	}
	if gd0Has(e.permsOf(owner.ID), "ORG_AUDIT_VIEW") {
		t.Error("admin gỡ quyền ORG_OWNER không có tác dụng")
	}

	// Vai khác: ORG_ADMIN (không phải admin hệ thống) sửa được trong phạm vi quyền tổ chức.
	if err := svc.AddPermissionsToRole(ctx, academic.ID, &org.ID, false, dto.AddPermissionsToRoleDTO{PermissionIDs: audit}); err != nil {
		t.Errorf("sửa quyền ORG_ACADEMIC: %v", err)
	}
	err := svc.AddPermissionsToRole(ctx, academic.ID, &org.ID, false, dto.AddPermissionsToRoleDTO{PermissionIDs: []uuid.UUID{e.permIDs["SYSTEM_SETTINGS_MANAGE"]}})
	if !errors.Is(err, ErrPermissionNotOrgScope) {
		t.Errorf("gán quyền hệ thống cho org role: err = %v, muốn ErrPermissionNotOrgScope", err)
	}
}

// RequireOrgPermission: system role ORG_OWNER không còn qua ở tổ chức mình không có org role; org role của tổ chức A
// không qua ở tổ chức B; quản trị hệ thống (vai đang chọn mang SYSTEM_SETTINGS_MANAGE) qua ở mọi tổ chức.
func TestGD0_RequireOrgPermission_ChiOrgRoleDungToChucHoacAdmin_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	orgA, orgB := e.org(), e.org()
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	sysOwnerRole := model.SystemRole{Name: "ORG_OWNER", Status: "active"}
	mustCreate(t, e.db, &sysOwnerRole)
	sysAdminRole := model.SystemRole{Name: "SYSTEM_ADMIN", Status: "active"}
	mustCreate(t, e.db, &sysAdminRole)
	for _, p := range gd0OldOrgPerms {
		mustCreate(t, e.db, &model.SystemRolePermission{SystemRoleID: sysOwnerRole.ID, PermissionID: e.permIDs[p]})
	}
	for _, id := range e.permIDs { // seeder mở rộng "*" thành mọi quyền
		mustCreate(t, e.db, &model.SystemRolePermission{SystemRoleID: sysAdminRole.ID, PermissionID: id})
	}
	hold := func(u model.User, r model.SystemRole) {
		mustCreate(t, e.db, &model.UserSystemRole{UserID: u.ID, SystemRoleID: r.ID, Status: model.UserSystemRoleStatusActive})
	}

	sysOwner := e.user("sys-owner")
	hold(sysOwner, sysOwnerRole)
	orgAdmin := e.user("org-admin")
	e.grantOrgRole(orgAdmin, orgA, e.roleNamed(orgA, repository.OrgAdminRoleName))
	accountant := e.user("accountant")
	e.grantOrgRole(accountant, orgA, e.roleNamed(orgA, repository.OrgAccountantRoleName))
	admin := e.user("admin")
	hold(admin, sysAdminRole)

	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	checker := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db),
		uorRepo, repository.NewRoleRepository(e.db))
	gate := checker.RequireOrgPermission("id", "ORG_MEMBERS_MANAGE")
	status := func(u model.User, activeRole string, active *uuid.UUID, target uuid.UUID) int {
		app := fiber.New()
		app.Get("/orgs/:id", func(c *fiber.Ctx) error {
			c.Locals("user_id", u.ID)
			c.Locals("active_role", activeRole)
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
		user   model.User
		role   string
		active *uuid.UUID
		target uuid.UUID
		want   int
	}{
		{"SystemORG_OWNER_KhongOrgRole_ActiveA", sysOwner, "ORG_OWNER", &orgA.ID, orgA.ID, fiber.StatusForbidden},
		{"SystemORG_OWNER_KhongActiveOrg", sysOwner, "ORG_OWNER", nil, orgB.ID, fiber.StatusForbidden},
		{"OrgAdminA_ToChucA", orgAdmin, repository.OrgAdminRoleName, &orgA.ID, orgA.ID, fiber.StatusOK},
		{"OrgAdminA_SangToChucB", orgAdmin, repository.OrgAdminRoleName, &orgA.ID, orgB.ID, fiber.StatusForbidden},
		{"OrgAdminA_ActiveB_ToChucB", orgAdmin, repository.OrgAdminRoleName, &orgB.ID, orgB.ID, fiber.StatusForbidden},
		{"OrgAdminA_ActiveB_ToChucA", orgAdmin, repository.OrgAdminRoleName, &orgB.ID, orgA.ID, fiber.StatusForbidden},
		{"KeToanA_ThieuQuyen", accountant, repository.OrgAccountantRoleName, &orgA.ID, orgA.ID, fiber.StatusForbidden},
		{"AdminHeThong_ToChucBatKy", admin, "SYSTEM_ADMIN", nil, orgB.ID, fiber.StatusOK},
		{"AdminHeThong_DangVaiKhac", admin, "STUDENT", nil, orgB.ID, fiber.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := status(tc.user, tc.role, tc.active, tc.target); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}

// Review M1: vai cùng tên vai mặc định có sẵn từ trước (tổ chức tự tạo "ORG_ADMIN"), hoặc vai mặc định đã đổi tên rồi tạo lại
// tên đó, KHÔNG được backfill cấp bộ quyền mặc định. ORG_OWNER (tên luôn giữ riêng) vẫn luôn đủ quyền.
func TestGD0_Backfill_KhongNangQuyenVaiTrungTenCoSan_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	org := e.org()
	preAdmin := e.role(org, repository.OrgAdminRoleName, "REPORTS_VIEW_ORG")
	preOwner := e.role(org, repository.OrgOwnerRoleName, gd0OldOrgPerms...)

	rep, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.permsOf(preAdmin.ID); !gd0SameSet(got, []string{"REPORTS_VIEW_ORG"}) {
		t.Errorf("vai ORG_ADMIN tự tạo bị nâng quyền: %v", got)
	}
	if rep.Skipped != 1 {
		t.Errorf("Skipped = %d, muốn 1", rep.Skipped)
	}
	if got := e.permsOf(preOwner.ID); len(got) != 30 {
		t.Errorf("ORG_OWNER có sẵn phải đủ 30 quyền, có %d", len(got))
	}

	// Vai ORG_ACADEMIC do backfill tạo bị đổi tên, rồi admin tạo lại tên ORG_ACADEMIC (qua API, không có dấu vai mặc định).
	academic := e.roleNamed(org, repository.OrgAcademicRoleName)
	e.must(e.db.Model(&academic).Update("name", "Giáo vụ cũ").Error)
	roles := NewRoleService(repository.NewRoleRepository(e.db), repository.NewPermissionRepository(e.db))
	recreated, err := roles.CreateRole(ctx, nil, true, dto.CreateRoleDTO{Name: repository.OrgAcademicRoleName, OrganizationID: org.ID})
	if err != nil {
		t.Fatalf("admin tạo lại ORG_ACADEMIC: %v", err)
	}
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	if got := e.permsOf(recreated.ID); len(got) != 0 {
		t.Errorf("vai tạo lại tên ORG_ACADEMIC bị cấp quyền mặc định: %v", got)
	}

	// Người trong tổ chức không tạo/đổi tên vai thành tên mặc định.
	if _, err := roles.CreateRole(ctx, &org.ID, false, dto.CreateRoleDTO{Name: "org_accountant ", OrganizationID: org.ID}); !errors.Is(err, ErrOrgRoleNameDefault) {
		t.Errorf("tạo vai tên mặc định: err = %v, muốn ErrOrgRoleNameDefault", err)
	}
	custom, err := roles.CreateRole(ctx, &org.ID, false, dto.CreateRoleDTO{Name: "Trợ giảng", OrganizationID: org.ID})
	if err != nil {
		t.Fatal(err)
	}
	name := "ORG_TEACHER"
	if _, err := roles.UpdateRole(ctx, custom.ID, &org.ID, false, dto.UpdateRoleDTO{Name: &name}); !errors.Is(err, ErrOrgRoleNameDefault) {
		t.Errorf("đổi tên vai thành tên mặc định: err = %v, muốn ErrOrgRoleNameDefault", err)
	}
}

func (e *gd0Env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// Review M2: lần khởi động thứ hai (không có gì mới) không xử lý tổ chức nào.
func TestGD0_Backfill_LanKhoiDongSauKhongDungToChucNao_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		o := e.org()
		e.role(o, repository.OrgOwnerRoleName, gd0OldOrgPerms...)
		e.role(o, "Quản lý", "ORG_MEMBERS_MANAGE")
	}
	first, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil || first.OrgsProcessed != 3 {
		t.Fatalf("lần 1: %+v err=%v, muốn 3 tổ chức", first, err)
	}
	second, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil || second != (repository.OrgRolePermissionsReport{}) {
		t.Errorf("lần 2: %+v err=%v, muốn không xử lý tổ chức nào", second, err)
	}
	// Có việc mới (gỡ một quyền của ORG_OWNER) thì chỉ đúng tổ chức đó được xử lý.
	var owner model.Role
	e.must(e.db.Where("name = ?", repository.OrgOwnerRoleName).First(&owner).Error)
	e.db.Where("role_id = ? AND permission_id = ?", owner.ID, e.permIDs["ORG_AUDIT_VIEW"]).Delete(&model.RolePermission{})
	third, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	if err != nil || third.OrgsProcessed != 1 || third.DefaultGrants != 1 {
		t.Errorf("lần 3: %+v err=%v, muốn 1 tổ chức, 1 quyền", third, err)
	}
	// ctx hết hạn: dừng, trả lỗi, không treo.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := repository.BackfillOrgRolePermissions(cctx, e.db); err == nil {
		t.Error("ctx đã huỷ mà backfill không báo lỗi")
	}
}

// Review H2: chủ tổ chức duy nhất của tổ chức còn hoạt động không xoá được tài khoản; có chủ khác hoặc tổ chức đã xoá thì được.
func TestGD0_XoaTaiKhoan_ChuToChucDuyNhat_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	org := e.org()
	if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
		t.Fatal(err)
	}
	owner, other := e.user("sole-owner"), e.user("other-owner")
	hash, err := utils.HashPassword(qa8Password)
	if err != nil {
		t.Fatal(err)
	}
	e.must(e.db.Model(&model.User{}).Where("id = ?", owner.ID).Update("password_hash", hash).Error)
	ownerRole := e.roleNamed(org, repository.OrgOwnerRoleName)
	e.grantOrgRole(owner, org, ownerRole)

	svc := NewAuthService(nil, repository.NewUserRepository(e.db), nil, repository.NewUserOrganizationRoleRepository(e.db), nil, nil, nil, nil)
	svc.SetTeacherMoneyReader(repository.NewWalletRepository(e.db))
	if err := svc.DeleteAccount(ctx, owner.ID, dto.DeleteAccountDto{Password: qa8Password}); !errors.Is(err, ErrLastOrgOwner) {
		t.Fatalf("chủ duy nhất xoá tài khoản: err = %v, muốn ErrLastOrgOwner", err)
	}
	var u model.User
	e.must(e.db.First(&u, "id = ?", owner.ID).Error)
	if !u.IsActive {
		t.Fatal("tài khoản bị khoá dù bị chặn")
	}
	// Chủ thứ hai là tài khoản đã khoá: vẫn tính là không có chủ khác.
	e.grantOrgRole(other, org, ownerRole)
	e.must(e.db.Model(&model.User{}).Where("id = ?", other.ID).Update("is_active", false).Error)
	if err := svc.DeleteAccount(ctx, owner.ID, dto.DeleteAccountDto{Password: qa8Password}); !errors.Is(err, ErrLastOrgOwner) {
		t.Errorf("chủ khác đã bị khoá: err = %v, muốn ErrLastOrgOwner", err)
	}
	e.must(e.db.Model(&model.User{}).Where("id = ?", other.ID).Update("is_active", true).Error)
	if err := svc.DeleteAccount(ctx, owner.ID, dto.DeleteAccountDto{Password: qa8Password}); err != nil {
		t.Errorf("còn chủ khác: %v", err)
	}
}

// Review M3: system role không được đặt tên vai mặc định của tổ chức (claim active_role chỉ mang tên).
func TestGD0_SystemRole_KhongDatTenVaiMacDinhToChuc_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	svc := NewSystemRoleService(repository.NewSystemRoleRepository(e.db), repository.NewPermissionRepository(e.db))
	for _, name := range []string{"ORG_ADMIN", "org_academic", " ORG_ACCOUNTANT", "ORG_TEACHER", "ORG_STUDENT"} {
		if _, err := svc.CreateSystemRole(ctx, dto.CreateSystemRoleDTO{Name: name}); !errors.Is(err, ErrSystemRoleNameExists) {
			t.Errorf("tạo system role %q: err = %v, muốn ErrSystemRoleNameExists", name, err)
		}
	}
	r, err := svc.CreateSystemRole(ctx, dto.CreateSystemRoleDTO{Name: "COACH"})
	if err != nil {
		t.Fatal(err)
	}
	n := "ORG_ADMIN"
	if _, err := svc.UpdateSystemRole(ctx, r.ID, dto.UpdateSystemRoleDTO{Name: &n}); !errors.Is(err, ErrSystemRoleNameExists) {
		t.Errorf("đổi tên system role thành ORG_ADMIN: err = %v", err)
	}
}

// Review lần 2: xoá tài khoản của một chủ chạy song song với gỡ vai chủ còn lại (hoặc hai chủ cùng xoá tài khoản) phải xếp
// hàng: tổ chức luôn còn ít nhất một chủ đang hiệu lực. Bỏ khoá ở DeactivateUnlessSoleOwner thì ca này có lúc ĐỎ.
func TestGD0_XoaTaiKhoanSongSong_ToChucLuonConChu_Postgres(t *testing.T) {
	e := newGD0Env(t)
	ctx := context.Background()
	hash, err := utils.HashPassword(qa8Password)
	if err != nil {
		t.Fatal(err)
	}
	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	auth := NewAuthService(nil, repository.NewUserRepository(e.db), nil, uorRepo, nil, nil, nil, nil)
	auth.SetTeacherMoneyReader(repository.NewWalletRepository(e.db))
	members := NewUserOrganizationRoleService(uorRepo, repository.NewUserRepository(e.db), repository.NewRoleRepository(e.db), repository.NewOrganizationRepository(e.db), nil)
	admin := e.user("admin")

	activeOwners := func(org model.Organization) int64 {
		var n int64
		e.must(e.db.Raw(`SELECT count(*) FROM user_organization_roles uor
JOIN roles r ON r.id = uor.role_id AND r.name = 'ORG_OWNER'
JOIN users u ON u.id = uor.user_id AND u.is_active
WHERE uor.organization_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL`, org.ID).Scan(&n).Error)
		return n
	}
	setup := func() (model.Organization, [2]model.User, [2]model.UserOrganizationRole) {
		org := e.org()
		if _, err := repository.BackfillOrgRolePermissions(ctx, e.db); err != nil {
			t.Fatal(err)
		}
		ownerRole := e.roleNamed(org, repository.OrgOwnerRoleName)
		var us [2]model.User
		var uors [2]model.UserOrganizationRole
		for i := range us {
			us[i] = e.user(fmt.Sprintf("co-owner-%d", i))
			e.must(e.db.Model(&model.User{}).Where("id = ?", us[i].ID).Update("password_hash", hash).Error)
			uors[i] = model.UserOrganizationRole{UserID: us[i].ID, RoleID: ownerRole.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive}
			mustCreate(t, e.db, &uors[i])
		}
		return org, us, uors
	}
	run := func(a, b func() error) [2]error {
		var errs [2]error
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, f := range []func() error{a, b} {
			wg.Add(1)
			go func(i int, f func() error) {
				defer wg.Done()
				<-start
				errs[i] = f()
			}(i, f)
		}
		close(start)
		wg.Wait()
		return errs
	}
	del := func(u model.User) func() error {
		return func() error { return auth.DeleteAccount(ctx, u.ID, dto.DeleteAccountDto{Password: qa8Password}) }
	}

	for i := 0; i < 5; i++ {
		// Hai chủ cùng xoá tài khoản: đúng một người được.
		org, us, _ := setup()
		errs := run(del(us[0]), del(us[1]))
		blocked := 0
		for _, err := range errs {
			if errors.Is(err, ErrLastOrgOwner) {
				blocked++
			} else if err != nil {
				t.Fatalf("lượt %d xoá tài khoản: %v", i, err)
			}
		}
		if blocked != 1 || activeOwners(org) != 1 {
			t.Fatalf("lượt %d hai chủ cùng xoá: chặn %d, còn %d chủ (muốn 1, 1) errs=%v", i, blocked, activeOwners(org), errs)
		}

		// Một chủ xoá tài khoản, admin gỡ vai chủ của người kia cùng lúc.
		org, us, uors := setup()
		errs = run(del(us[0]), func() error {
			return members.RevokeOrgRoleFromUser(ctx, us[1].ID, uors[1].ID, admin.ID, nil, true)
		})
		for _, err := range errs {
			if err != nil && !errors.Is(err, ErrLastOrgOwner) {
				t.Fatalf("lượt %d xoá+gỡ: %v", i, err)
			}
		}
		if n := activeOwners(org); n < 1 {
			t.Fatalf("lượt %d xoá+gỡ song song: tổ chức còn %d chủ, errs=%v", i, n, errs)
		}
	}
}
