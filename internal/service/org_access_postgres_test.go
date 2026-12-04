package service

// GD0 B0b (Postgres thật, schema tạm): helper quyền tổ chức service/org_access.go với PermissionChecker thật, vai mặc định sau
// BackfillOrgRolePermissions (ORG_OWNER/ORG_ADMIN/ORG_ACADEMIC/ORG_ACCOUNTANT/ORG_TEACHER/ORG_STUDENT), vai tuỳ chỉnh có / không
// có quyền, vai cũ ORG_MEMBERS_MANAGE (nhận quyền tương thích), người ngoài, admin hệ thống và system role ORG_OWNER.
//
// Cho orgAllows tính system role thì ca admin hệ thống / system ORG_OWNER ĐỎ; bỏ kiểm tổ chức còn sống thì ca "tổ chức xoá mềm"
// ĐỎ; xét theo tổ chức đang chọn thay vì tổ chức của lớp thì ca hai tổ chức ĐỎ; bỏ khoá phí sàn khỏi orgManagesClass (hoặc thêm vào orgReadsClass)
// thì ca khoá ĐỎ; quay lại ORG_MEMBERS_MANAGE làm cổng lớp thì ca kế toán / vai chỉ quản lý thành viên ĐỎ.

import (
	"context"
	"sort"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type orgAccessEnv struct {
	*gd0Env
	checker   *middleware.PermissionChecker
	classRepo *repository.ClassRepository
}

func newOrgAccessEnv(t *testing.T) *orgAccessEnv {
	t.Helper()
	e := &orgAccessEnv{gd0Env: newGD0Env(t)}
	e.checker = middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db),
		repository.NewUserOrganizationRoleRepository(e.db), repository.NewRoleRepository(e.db))
	e.classRepo = repository.NewClassRepository(e.db)
	return e
}

func (e *orgAccessEnv) backfill() {
	e.t.Helper()
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), e.db); err != nil {
		e.t.Fatal(err)
	}
}

func (e *orgAccessEnv) class(org *model.Organization) model.Class {
	e.t.Helper()
	c := model.Class{Name: "B0b class " + uuid.NewString()[:6], Status: "active"}
	if org != nil {
		c.OrganizationID = &org.ID
	}
	mustCreate(e.t, e.db, &c)
	return c
}

// systemRole: user giữ system role name (active) mang perms.
func (e *orgAccessEnv) systemRole(u model.User, name string, perms ...string) {
	e.t.Helper()
	r := model.SystemRole{Name: name + "-" + uuid.NewString()[:6], Status: "active"}
	mustCreate(e.t, e.db, &r)
	for _, p := range perms {
		mustCreate(e.t, e.db, &model.SystemRolePermission{SystemRoleID: r.ID, PermissionID: e.permIDs[p]})
	}
	mustCreate(e.t, e.db, &model.UserSystemRole{UserID: u.ID, SystemRoleID: r.ID, Status: model.UserSystemRoleStatusActive})
}

func (e *orgAccessEnv) allows(u model.User, org uuid.UUID, perms ...string) bool {
	e.t.Helper()
	ok, err := orgAllows(context.Background(), e.classRepo, e.checker, u.ID, &org, perms...)
	if err != nil {
		e.t.Fatalf("orgAllows: %v", err)
	}
	return ok
}

func (e *orgAccessEnv) manages(ctx context.Context, u model.User, c model.Class, perms ...string) bool {
	e.t.Helper()
	ok, err := orgManagesClass(ctx, e.classRepo, e.checker, u.ID, &c, perms...)
	if err != nil {
		e.t.Fatalf("orgManagesClass: %v", err)
	}
	return ok
}

func TestOrgAccess_MaTranVai_Postgres(t *testing.T) {
	e := newOrgAccessEnv(t)
	ctx := context.Background()
	orgA, orgB := e.org(), e.org()
	// Vai tuỳ chỉnh tạo TRƯỚC GD0 mang ORG_MEMBERS_MANAGE: backfill cấp quyền tương thích.
	legacyRole := e.role(orgA, "QUAN_LY_CU", "ORG_MEMBERS_MANAGE")
	e.backfill()

	actors := map[string]model.User{}
	grantNamed := func(key, roleName string) {
		u := e.user(key)
		e.grantOrgRole(u, orgA, e.roleNamed(orgA, roleName))
		actors[key] = u
	}
	grantNamed("owner", repository.OrgOwnerRoleName)
	grantNamed("admin", repository.OrgAdminRoleName)
	grantNamed("academic", repository.OrgAcademicRoleName)
	grantNamed("accountant", repository.OrgAccountantRoleName)
	grantNamed("org-teacher", repository.OrgTeacherRoleName)
	grantNamed("org-student", repository.OrgStudentRoleName)
	withView := e.user("custom-view")
	e.grantOrgRole(withView, orgA, e.role(orgA, "XEM_LOP", "ORG_CLASSES_VIEW"))
	actors["custom-view"] = withView
	without := e.user("custom-none")
	e.grantOrgRole(without, orgA, e.role(orgA, "BAO_CAO", "REPORTS_VIEW_ORG", "ORG_DASHBOARD_VIEW"))
	actors["custom-none"] = without
	membersOnly := e.user("members-only") // vai tạo SAU GD0 chỉ có ORG_MEMBERS_MANAGE: không còn quản lý lớp
	membersRole := e.role(orgA, "CHI_THANH_VIEN", "ORG_MEMBERS_MANAGE")
	e.grantOrgRole(membersOnly, orgA, membersRole)
	actors["members-only"] = membersOnly
	legacy := e.user("legacy")
	e.grantOrgRole(legacy, orgA, legacyRole)
	actors["legacy"] = legacy
	actors["outsider"] = e.user("outsider")
	ownerB := e.user("owner-b") // chủ tổ chức B: không có quyền gì ở A
	e.grantOrgRole(ownerB, orgB, e.roleNamed(orgB, repository.OrgOwnerRoleName))
	actors["owner-b"] = ownerB
	sysAdmin := e.user("sys-admin")
	all := make([]string, 0, len(e.permIDs))
	for name := range e.permIDs {
		all = append(all, name)
	}
	e.systemRole(sysAdmin, "SYSTEM_ADMIN", all...)
	actors["sys-admin"] = sysAdmin
	sysOwner := e.user("sys-owner") // system role ORG_OWNER mang quyền tổ chức, không có org role nào
	e.systemRole(sysOwner, "ORG_OWNER", "ORG_MEMBERS_MANAGE", "ORG_CLASSES_MANAGE", "ORG_ASSIGNMENTS_MANAGE", "ORG_LEAVE_APPROVE")
	actors["sys-owner"] = sysOwner

	classA := e.class(&orgA)
	type want struct{ classRead, classWrite, assignRead, assignWrite, schedWrite, leave, insight, alerts bool }
	full := want{true, true, true, true, true, true, true, true}
	none := want{}
	expect := map[string]want{
		"owner":        full,
		"admin":        full,
		"academic":     full,
		"legacy":       full, // quyền tương thích: hành vi cũ của vai ORG_MEMBERS_MANAGE giữ nguyên
		"accountant":   none,
		"org-teacher":  none,
		"org-student":  none,
		"custom-view":  {classRead: true, assignRead: true},
		"custom-none":  none,
		"members-only": none,
		"outsider":     none,
		"owner-b":      none,
		"sys-admin":    none,
		"sys-owner":    none,
	}
	keys := make([]string, 0, len(expect))
	for k := range expect {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w, u := expect[k], actors[k]
		t.Run(k, func(t *testing.T) {
			check := func(name string, perms []string, wantOK bool) {
				t.Helper()
				if got := e.allows(u, orgA.ID, perms...); got != wantOK {
					t.Errorf("orgAllows %s = %v, muốn %v", name, got, wantOK)
				}
				if got := e.manages(ctx, u, classA, perms...); got != wantOK {
					t.Errorf("orgManagesClass %s = %v, muốn %v", name, got, wantOK)
				}
				managed, err := managedOrgIDsOf(ctx, e.classRepo, e.checker, u.ID, nil, perms...)
				if err != nil {
					t.Fatal(err)
				}
				got := false
				for _, id := range managed {
					got = got || id == orgA.ID
				}
				if got != wantOK {
					t.Errorf("managedOrgIDsOf %s = %v, muốn có A=%v", name, managed, wantOK)
				}
			}
			check("đọc lớp", orgClassReadPerms, w.classRead)
			check("ghi lớp", orgClassWritePerms, w.classWrite)
			check("đọc bài tập", orgAssignmentReadPerms, w.assignRead)
			check("ghi bài tập", orgAssignmentWritePerms, w.assignWrite)
			check("lịch / điểm danh", orgScheduleWritePerms, w.schedWrite)
			check("duyệt nghỉ", orgLeaveApprovePerms, w.leave)
			check("học viên", orgInsightReadPerms, w.insight)
			check("cảnh báo", orgAlertWritePerms, w.alerts)
		})
	}

	// ActiveOrgRoleNamedExists (tạo lớp: ORG_TEACHER): theo TÊN vai, không theo quyền; system role không tính.
	for k, want := range map[string]bool{"owner": true, "admin": false, "org-teacher": false, "sys-owner": false, "owner-b": false} {
		got, err := e.classRepo.ActiveOrgRoleNamedExists(ctx, actors[k].ID, orgA.ID, repository.OrgOwnerRoleName)
		if err != nil || got != want {
			t.Errorf("ActiveOrgRoleNamedExists(%s, A, ORG_OWNER) = %v err=%v, muốn %v", k, got, err, want)
		}
	}
}

func TestOrgAccess_ThatBaiDong_Postgres(t *testing.T) {
	e := newOrgAccessEnv(t)
	ctx := context.Background()
	orgDel, orgInactive, orgRoleOff, orgRevoked, orgLocked := e.org(), e.org(), e.org(), e.org(), e.org()
	e.backfill()
	owner := func(org model.Organization) model.User {
		u := e.user("owner")
		e.grantOrgRole(u, org, e.roleNamed(org, repository.OrgOwnerRoleName))
		return u
	}
	perms := orgClassWritePerms

	// Đối chứng: trước khi tắt, mọi chủ đều có quyền (test không đỏ vì lý do khác).
	cases := []struct {
		name  string
		org   model.Organization
		owner model.User
		off   func(org model.Organization, u model.User)
	}{
		{"tổ chức xoá mềm", orgDel, owner(orgDel), func(org model.Organization, _ model.User) {
			if err := repository.NewOrganizationRepository(e.db).DeleteOrganization(ctx, org.ID, false); err != nil {
				t.Fatal(err)
			}
		}},
		{"tổ chức không hoạt động", orgInactive, owner(orgInactive), func(org model.Organization, _ model.User) {
			e.db.Model(&model.Organization{}).Where("id = ?", org.ID).Update("status", "inactive")
		}},
		{"vai inactive", orgRoleOff, owner(orgRoleOff), func(org model.Organization, _ model.User) {
			e.db.Model(&model.Role{}).Where("id = ?", e.roleNamed(org, repository.OrgOwnerRoleName).ID).Update("status", "inactive")
		}},
		{"bản gán bị thu hồi", orgRevoked, owner(orgRevoked), func(org model.Organization, u model.User) {
			e.db.Model(&model.UserOrganizationRole{}).Where("user_id = ? AND organization_id = ?", u.ID, org.ID).
				Update("status", model.UserOrgRoleStatusInactive)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := e.class(&tc.org)
			if !e.allows(tc.owner, tc.org.ID, perms...) || !e.manages(ctx, tc.owner, c, perms...) {
				t.Fatal("đối chứng: chủ tổ chức phải có quyền trước khi tắt")
			}
			if ok, _ := e.classRepo.ActiveOrgRoleNamedExists(ctx, tc.owner.ID, tc.org.ID, repository.OrgOwnerRoleName); !ok {
				t.Fatal("đối chứng: ActiveOrgRoleNamedExists phải đúng trước khi tắt")
			}
			tc.off(tc.org, tc.owner)
			if e.allows(tc.owner, tc.org.ID, perms...) {
				t.Error("orgAllows vẫn đúng")
			}
			if e.manages(ctx, tc.owner, c, perms...) {
				t.Error("orgManagesClass vẫn đúng")
			}
			if ids, err := managedOrgIDsOf(ctx, e.classRepo, e.checker, tc.owner.ID, nil, perms...); err != nil || len(ids) != 0 {
				t.Errorf("managedOrgIDsOf = %v err=%v, muốn rỗng", ids, err)
			}
			if ids, err := managedOrgIDsOf(ctx, e.classRepo, e.checker, tc.owner.ID, &tc.org.ID, perms...); err != nil || len(ids) != 0 {
				t.Errorf("managedOrgIDsOf(onlyOrg) = %v err=%v, muốn rỗng", ids, err)
			}
			if ok, err := e.classRepo.ActiveOrgRoleNamedExists(ctx, tc.owner.ID, tc.org.ID, repository.OrgOwnerRoleName); err != nil || ok {
				t.Errorf("ActiveOrgRoleNamedExists = %v err=%v, muốn false", ok, err)
			}
			// Trạng thái tổ chức kiểm tường minh ở orgAllows (OrganizationActive), không dựa vào bộ lọc bên trong
			// PermissionChecker: authorizer luôn đồng ý vẫn không cấp quyền ở tổ chức xoá / không hoạt động.
			if tc.name == "tổ chức xoá mềm" || tc.name == "tổ chức không hoạt động" {
				always := pfOrgAuthz{owner: tc.owner.ID, orgID: tc.org.ID}
				if ok, err := orgAllows(ctx, e.classRepo, always, tc.owner.ID, &tc.org.ID, perms...); err != nil || ok {
					t.Errorf("orgAllows với authorizer luôn đồng ý = %v err=%v, muốn false", ok, err)
				}
			}
		})
	}

	t.Run("lớp cá nhân, tổ chức nil, không có authorizer, không truyền quyền", func(t *testing.T) {
		u := owner(orgLocked)
		personal := e.class(nil)
		if e.manages(ctx, u, personal, perms...) {
			t.Error("lớp cá nhân (organization_id NULL) không thuộc tổ chức nào")
		}
		if ok, err := orgAllows(ctx, e.classRepo, e.checker, u.ID, nil, perms...); err != nil || ok {
			t.Errorf("orgID nil: %v %v", ok, err)
		}
		nilOrg := uuid.Nil
		if ok, err := orgAllows(ctx, e.classRepo, e.checker, u.ID, &nilOrg, perms...); err != nil || ok {
			t.Errorf("orgID uuid.Nil: %v %v", ok, err)
		}
		if ok, err := orgAllows(ctx, e.classRepo, nil, u.ID, &orgLocked.ID, perms...); err != nil || ok {
			t.Errorf("authz nil: %v %v", ok, err)
		}
		if ok, err := orgAllows(ctx, e.classRepo, e.checker, u.ID, &orgLocked.ID); err != nil || ok {
			t.Errorf("không truyền quyền: %v %v", ok, err)
		}
		if ok, err := orgManagesClass(ctx, e.classRepo, e.checker, u.ID, nil, perms...); err != nil || ok {
			t.Errorf("lớp nil: %v %v", ok, err)
		}
		if ids, err := managedOrgIDsOf(ctx, e.classRepo, nil, u.ID, nil, perms...); err != nil || ids != nil {
			t.Errorf("managedOrgIDsOf authz nil: %v %v", ids, err)
		}
	})

	t.Run("lớp khoá phí sàn: ghi không nâng quyền, đọc vẫn được, orgClassGrant báo khoá", func(t *testing.T) {
		u := owner(orgLocked)
		c := e.class(&orgLocked)
		locked := WithPartnerGate(ctx, manageLockGate{db: e.db, classes: map[uuid.UUID]bool{c.ID: true}})
		if e.manages(locked, u, c, perms...) {
			t.Error("orgManagesClass trên lớp khoá phải false")
		}
		granted, isLocked, err := orgClassGrant(locked, e.classRepo, e.checker, u.ID, &c, perms...)
		if err != nil || !granted || !isLocked {
			t.Errorf("orgClassGrant = granted %v locked %v err %v, muốn true/true", granted, isLocked, err)
		}
		// Người không có quyền không được biết lớp đang khoá.
		stranger := e.user("stranger")
		if granted, isLocked, _ := orgClassGrant(locked, e.classRepo, e.checker, stranger.ID, &c, perms...); granted || isLocked {
			t.Errorf("người ngoài: granted %v locked %v, muốn false/false", granted, isLocked)
		}
		if elevated, err := classAccessAsAdmin(locked, e.classRepo, e.checker, u.ID, c.ID, false, perms); err != nil || elevated {
			t.Errorf("classAccessAsAdmin lớp khoá = %v err=%v, muốn false", elevated, err)
		}
		// Quyết định 04/12: với vai tổ chức lớp khoá là CHỈ ĐỌC.
		if ok, err := orgReadsClass(locked, e.classRepo, e.checker, u.ID, &c, orgClassReadPerms...); err != nil || !ok {
			t.Errorf("orgReadsClass lớp khoá = %v err=%v, muốn true", ok, err)
		}
		if elevated, err := classReadAccessAsAdmin(locked, e.classRepo, e.checker, u.ID, c.ID, false, orgClassReadPerms); err != nil || !elevated {
			t.Errorf("classReadAccessAsAdmin lớp khoá = %v err=%v, muốn true", elevated, err)
		}
		if ok, err := orgReadsClass(locked, e.classRepo, e.checker, stranger.ID, &c, orgClassReadPerms...); err != nil || ok {
			t.Errorf("orgReadsClass người ngoài = %v err=%v, muốn false", ok, err)
		}
		if !e.manages(ctx, u, c, perms...) {
			t.Error("đối chứng: không khoá thì chủ quản lý được lớp")
		}
	})

	t.Run("lỗi đọc dữ liệu thành lỗi, không thành cho phép", func(t *testing.T) {
		u := owner(orgLocked)
		c := e.class(&orgLocked)
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if ok, err := orgAllows(cancelled, e.classRepo, e.checker, u.ID, &orgLocked.ID, perms...); err == nil || ok {
			t.Errorf("orgAllows khi lỗi DB = %v err=%v, muốn lỗi", ok, err)
		}
		if ok, err := orgManagesClass(cancelled, e.classRepo, e.checker, u.ID, &c, perms...); err == nil || ok {
			t.Errorf("orgManagesClass khi lỗi DB = %v err=%v, muốn lỗi", ok, err)
		}
		if _, err := managedOrgIDsOf(cancelled, e.classRepo, e.checker, u.ID, nil, perms...); err == nil {
			t.Error("managedOrgIDsOf khi lỗi DB: muốn lỗi")
		}
		if ok, err := orgReadsClass(cancelled, e.classRepo, e.checker, u.ID, &c, orgClassReadPerms...); err == nil || ok {
			t.Errorf("orgReadsClass khi lỗi DB = %v err=%v, muốn lỗi", ok, err)
		}
		// Lỗi authorizer (không phải lỗi DB) cũng vậy.
		if ok, err := orgAllows(ctx, e.classRepo, failingOrgAuthz{}, u.ID, &orgLocked.ID, perms...); err == nil || ok {
			t.Errorf("authorizer lỗi = %v err=%v, muốn lỗi", ok, err)
		}
	})
}

// Như dữ liệu demo (seeds/demo_org_members.go): teacher1 chủ ABC + giảng viên XYZ; teacher2 chủ XYZ + giảng viên ABC. Quyền xét
// theo tổ chức của LỚP, không theo tổ chức đang chọn: helper không nhận active_org_id nên đổi ngữ cảnh không mở rộng quyền.
func TestOrgAccess_TheoToChucCuaTaiNguyen_HaiToChuc_Postgres(t *testing.T) {
	e := newOrgAccessEnv(t)
	ctx := context.Background()
	abc, xyz := e.org(), e.org()
	e.backfill()
	t1, t2 := e.user("teacher1"), e.user("teacher2")
	e.grantOrgRole(t1, abc, e.roleNamed(abc, repository.OrgOwnerRoleName))
	e.grantOrgRole(t1, xyz, e.roleNamed(xyz, repository.OrgTeacherRoleName))
	e.grantOrgRole(t2, xyz, e.roleNamed(xyz, repository.OrgOwnerRoleName))
	e.grantOrgRole(t2, abc, e.roleNamed(abc, repository.OrgTeacherRoleName))
	classABC, classXYZ := e.class(&abc), e.class(&xyz)

	for _, perms := range [][]string{orgClassReadPerms, orgClassWritePerms, orgAssignmentWritePerms, orgLeaveApprovePerms, orgInsightReadPerms} {
		if !e.manages(ctx, t1, classABC, perms...) || e.manages(ctx, t1, classXYZ, perms...) {
			t.Errorf("teacher1 %v: chỉ quản lý lớp ABC", perms)
		}
		if !e.manages(ctx, t2, classXYZ, perms...) || e.manages(ctx, t2, classABC, perms...) {
			t.Errorf("teacher2 %v: chỉ quản lý lớp XYZ", perms)
		}
	}
	if ids, err := managedOrgIDsOf(ctx, e.classRepo, e.checker, t1.ID, nil, orgClassWritePerms...); err != nil || len(ids) != 1 || ids[0] != abc.ID {
		t.Errorf("managedOrgIDsOf(teacher1) = %v err=%v, muốn [ABC]", ids, err)
	}
	if ids, err := managedOrgIDsOf(ctx, e.classRepo, e.checker, t1.ID, &xyz.ID, orgClassWritePerms...); err != nil || len(ids) != 0 {
		t.Errorf("managedOrgIDsOf(teacher1, chỉ XYZ) = %v err=%v, muốn rỗng", ids, err)
	}
	if ids, err := managedOrgIDsOf(ctx, e.classRepo, e.checker, t1.ID, &abc.ID, orgClassWritePerms...); err != nil || len(ids) != 1 {
		t.Errorf("managedOrgIDsOf(teacher1, chỉ ABC) = %v err=%v, muốn [ABC]", ids, err)
	}
	if ok, _ := e.classRepo.ActiveOrgRoleNamedExists(ctx, t1.ID, xyz.ID, repository.OrgOwnerRoleName); ok {
		t.Error("teacher1 không phải chủ XYZ")
	}
}
