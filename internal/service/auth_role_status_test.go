package service

// Review bảo mật 04/12/2026: vai đã bị thu hồi (user_system_roles / user_organization_roles status khác active) vẫn
// còn dòng trong DB; SwitchRole/SelectRole trước đây chỉ kiểm "có dòng" nên giáo viên bị thu hồi switch lại được vào
// TEACHER và qua các cổng chỉ so chuỗi claim (open-design, lesson code, DenyActiveRole...). Refresh sau khi đổi vai
// cũng phải kiểm vai còn giữ, và sau khi được duyệt giáo viên thì phiên STUDENT/TEACHER_APPLICANT chuyển sang TEACHER.

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type rsUserRepo struct {
	repository.UserRepositoryInterface
	user *model.User
}

func (f *rsUserRepo) FindUserByID(context.Context, uuid.UUID) (*model.User, error) {
	return f.user, nil
}

type rsSystemRoles struct {
	repository.SystemRoleRepositoryInterface
	byID map[uuid.UUID]*model.SystemRole
}

func (f *rsSystemRoles) GetSystemRoleByID(_ context.Context, id uuid.UUID) (*model.SystemRole, error) {
	return f.byID[id], nil
}

func (f *rsSystemRoles) SystemRoleNameTakenFold(_ context.Context, name string, _ uuid.UUID) (bool, error) {
	for _, r := range f.byID {
		if strings.EqualFold(r.Name, name) {
			return true, nil
		}
	}
	return false, nil
}

type rsUserSystemRoles struct {
	repository.UserSystemRoleRepositoryInterface
	rows []model.UserSystemRole // mọi trạng thái
}

func (f *rsUserSystemRoles) FindByUserAndSystemRole(_ context.Context, _ uuid.UUID, roleID uuid.UUID) (*model.UserSystemRole, error) {
	for i := range f.rows {
		if f.rows[i].SystemRoleID == roleID {
			return &f.rows[i], nil
		}
	}
	return nil, nil
}

func (f *rsUserSystemRoles) FindByUserIDWithDetails(_ context.Context, _ uuid.UUID, status string) ([]model.UserSystemRole, error) {
	var out []model.UserSystemRole
	for _, r := range f.rows {
		if status == "" || r.Status == status {
			out = append(out, r)
		}
	}
	return out, nil
}

type rsUserOrgRoles struct {
	repository.UserOrganizationRoleRepositoryInterface
	row *model.UserOrganizationRole
}

func (f *rsUserOrgRoles) FindByUserRoleAndOrg(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*model.UserOrganizationRole, error) {
	return f.row, nil
}

func (f *rsUserOrgRoles) FindByUserAndOrganization(_ context.Context, _, _ uuid.UUID, status string) ([]model.UserOrganizationRole, error) {
	if f.row == nil || (status != "" && f.row.Status != status) {
		return nil, nil
	}
	return []model.UserOrganizationRole{*f.row}, nil
}

type rsEnv struct {
	svc                          *AuthService
	userID                       uuid.UUID
	teacher, student, coach      *model.SystemRole
	userRoles                    *rsUserSystemRoles
	orgRoles                     *rsUserOrgRoles
	orgID, orgRoleID, orgRoleRow uuid.UUID
}

func newRSEnv(t *testing.T) *rsEnv {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "role-status-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}
	mk := func(name string) *model.SystemRole {
		r := &model.SystemRole{Name: name, Status: "active"}
		r.ID = uuid.New()
		return r
	}
	e := &rsEnv{userID: uuid.New(), teacher: mk("TEACHER"), student: mk("STUDENT"), coach: mk("COACH"), orgID: uuid.New(), orgRoleID: uuid.New()}
	user := &model.User{IsActive: true}
	user.ID = e.userID
	e.userRoles = &rsUserSystemRoles{}
	e.orgRoles = &rsUserOrgRoles{}
	systemRoles := &rsSystemRoles{byID: map[uuid.UUID]*model.SystemRole{e.teacher.ID: e.teacher, e.student.ID: e.student, e.coach.ID: e.coach}}
	e.svc = NewAuthService(cfg, &rsUserRepo{user: user}, nil, e.orgRoles, e.userRoles, systemRoles, nil, rdb)
	return e
}

func (e *rsEnv) hold(role *model.SystemRole, status string) {
	e.userRoles.rows = append(e.userRoles.rows, model.UserSystemRole{UserID: e.userID, SystemRoleID: role.ID, SystemRole: role, Status: status})
}

func (e *rsEnv) holdOrgRole(name, status, roleStatus string) {
	org := &model.Organization{Name: "Trung tâm A"}
	org.ID = e.orgID
	role := &model.Role{Name: name, Status: roleStatus}
	role.ID = e.orgRoleID
	e.orgRoles.row = &model.UserOrganizationRole{UserID: e.userID, RoleID: e.orgRoleID, OrganizationID: e.orgID, Status: status, Role: role, Organization: org}
}

func (e *rsEnv) switchSystem(role *model.SystemRole) error {
	_, err := e.svc.SwitchRole(context.Background(), e.userID, uuid.New(), dto.SwitchRoleRequestDto{RoleID: role.ID.String(), RoleType: "system"})
	return err
}

func (e *rsEnv) switchOrg() (*dto.SelectRoleResponseDto, error) {
	return e.svc.SwitchRole(context.Background(), e.userID, uuid.New(), dto.SwitchRoleRequestDto{RoleID: e.orgRoleID.String(), RoleType: "organization", OrganizationID: e.orgID.String()})
}

func TestSwitchRole_RevokedSystemRoleRejected(t *testing.T) {
	e := newRSEnv(t)
	e.hold(e.student, model.UserSystemRoleStatusActive)
	e.hold(e.teacher, "revoked")
	if err := e.switchSystem(e.teacher); err == nil {
		t.Fatal("vai TEACHER đã bị thu hồi vẫn switch được vào token")
	}
	if err := e.switchSystem(e.student); err != nil {
		t.Fatalf("vai STUDENT đang active phải switch được: %v", err)
	}
}

func TestSwitchRole_OrgRoleStatusAndNameCollision(t *testing.T) {
	e := newRSEnv(t)
	e.holdOrgRole("ORG_TEACHER", model.UserOrgRoleStatusInactive, model.RoleStatusActive)
	if _, err := e.switchOrg(); err == nil {
		t.Fatal("org role đã bị gỡ (inactive) vẫn switch được")
	}
	e.holdOrgRole("ORG_TEACHER", model.UserOrgRoleStatusActive, "inactive")
	if _, err := e.switchOrg(); err == nil {
		t.Fatal("org role bị vô hiệu hoá vẫn switch được")
	}
	e.holdOrgRole("coach", model.UserOrgRoleStatusActive, model.RoleStatusActive)
	if _, err := e.switchOrg(); !errors.Is(err, ErrOrgRoleNameReserved) {
		t.Fatalf("org role trùng tên system role tuỳ chỉnh COACH (khác hoa thường): err=%v, muốn ErrOrgRoleNameReserved", err)
	}
	e.holdOrgRole("ORG_TEACHER", model.UserOrgRoleStatusActive, model.RoleStatusActive)
	res, err := e.switchOrg()
	if err != nil {
		t.Fatalf("org role ORG_TEACHER active phải switch được: %v", err)
	}
	if res.ActiveRole.RoleName != "ORG_TEACHER" {
		t.Fatalf("active_role = %q, muốn ORG_TEACHER", res.ActiveRole.RoleName)
	}
}

func TestResolveActiveRoleAfterRoleChange(t *testing.T) {
	ctx := context.Background()
	t.Run("được duyệt giáo viên khi đang ở vai STUDENT thì chuyển sang TEACHER", func(t *testing.T) {
		e := newRSEnv(t)
		e.hold(e.student, model.UserSystemRoleStatusActive)
		e.hold(e.teacher, model.UserSystemRoleStatusActive)
		got, _, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "STUDENT"})
		if err != nil || got != "TEACHER" {
			t.Fatalf("got %q err=%v, muốn TEACHER", got, err)
		}
	})
	t.Run("org role đã bị gỡ thì không được cấp lại", func(t *testing.T) {
		e := newRSEnv(t)
		e.hold(e.teacher, model.UserSystemRoleStatusActive)
		e.holdOrgRole("ORG_TEACHER", model.UserOrgRoleStatusInactive, model.RoleStatusActive)
		org := e.orgID
		if got, _, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "ORG_TEACHER", ActiveOrgID: &org}); err == nil {
			t.Fatalf("vai tổ chức đã bị gỡ vẫn được giữ: %q", got)
		}
	})
	t.Run("org role còn giữ thì giữ nguyên", func(t *testing.T) {
		e := newRSEnv(t)
		e.hold(e.teacher, model.UserSystemRoleStatusActive)
		e.holdOrgRole("ORG_TEACHER", model.UserOrgRoleStatusActive, model.RoleStatusActive)
		org := e.orgID
		if got, _, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "ORG_TEACHER", ActiveOrgID: &org}); err != nil || got != "ORG_TEACHER" {
			t.Fatalf("got %q err=%v, muốn ORG_TEACHER", got, err)
		}
	})
	t.Run("chủ cũ sau chuyển quyền giữ ORG_ADMIN thì về ORG_ADMIN cùng tổ chức", func(t *testing.T) {
		e := newRSEnv(t)
		e.hold(e.teacher, model.UserSystemRoleStatusActive)
		e.holdOrgRole("ORG_ADMIN", model.UserOrgRoleStatusActive, model.RoleStatusActive)
		org := e.orgID
		got, gotOrg, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "ORG_OWNER", ActiveOrgID: &org})
		if err != nil || got != "ORG_ADMIN" || gotOrg == nil || *gotOrg != org {
			t.Fatalf("got %q org=%v err=%v, muốn ORG_ADMIN trong tổ chức %s", got, gotOrg, err, org)
		}
	})
	t.Run("chủ cũ không giữ vai nào trong tổ chức thì về vai vào cửa, bỏ active_org", func(t *testing.T) {
		e := newRSEnv(t)
		e.hold(e.teacher, model.UserSystemRoleStatusActive)
		e.holdOrgRole("ORG_OWNER", model.UserOrgRoleStatusInactive, model.RoleStatusActive)
		org := e.orgID
		got, gotOrg, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "ORG_OWNER", ActiveOrgID: &org})
		if err != nil || got != "TEACHER" || gotOrg != nil {
			t.Fatalf("got %q org=%v err=%v, muốn TEACHER không có active_org", got, gotOrg, err)
		}
	})
	t.Run("chủ cũ không còn vai nào thì vẫn phải đăng nhập lại", func(t *testing.T) {
		e := newRSEnv(t)
		org := e.orgID
		if got, _, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "ORG_OWNER", ActiveOrgID: &org}); err == nil {
			t.Fatalf("không còn vai nào mà vẫn cấp %q", got)
		}
	})
	t.Run("so tên vai không phân biệt hoa thường và khoảng trắng", func(t *testing.T) {
		e := newRSEnv(t)
		e.holdOrgRole(" org_admin ", model.UserOrgRoleStatusActive, model.RoleStatusActive)
		org := e.orgID
		got, gotOrg, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "org_owner", ActiveOrgID: &org})
		if err != nil || got != "ORG_ADMIN" || gotOrg == nil || *gotOrg != org {
			t.Fatalf("got %q org=%v err=%v, muốn ORG_ADMIN", got, gotOrg, err)
		}
	})
	t.Run("bản gán không active thì không tính, kể cả repo trả về", func(t *testing.T) {
		e := newRSEnv(t)
		e.hold(e.teacher, model.UserSystemRoleStatusActive)
		e.holdOrgRole("ORG_ADMIN", model.UserOrgRoleStatusInactive, model.RoleStatusActive)
		org := e.orgID
		got, gotOrg, err := e.svc.resolveActiveRoleAfterRoleChange(ctx, &utils.Claims{UserID: e.userID, ActiveRole: "ORG_OWNER", ActiveOrgID: &org})
		if err != nil || got != "TEACHER" || gotOrg != nil {
			t.Fatalf("got %q org=%v err=%v, muốn TEACHER", got, gotOrg, err)
		}
	})
}
