package service

// Fixture chung cho test Postgres của hồ sơ nhân sự, hợp đồng, bảng công: hai tổ chức A và B với vai mặc
// định thật (BackfillOrgRolePermissions), PermissionChecker thật, cổng phí sàn giả.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// orgStaffEnv: tổ chức A có đủ vai mặc định, mỗi vai một người; B có chủ riêng.
type orgStaffEnv struct {
	*orgAccessEnv
	orgA, orgB model.Organization
	a          map[string]model.User // owner, admin, academic, accountant, teacher, student (đều là thành viên A)
	ownerB     model.User
	outsider   model.User
}

func newOrgStaffEnv(t *testing.T) *orgStaffEnv {
	t.Helper()
	e := &orgStaffEnv{orgAccessEnv: newOrgAccessEnv(t), a: map[string]model.User{}}
	e.orgA, e.orgB = e.org(), e.org()
	e.backfill()
	for key, role := range map[string]string{
		"owner": repository.OrgOwnerRoleName, "admin": repository.OrgAdminRoleName, "academic": repository.OrgAcademicRoleName,
		"accountant": repository.OrgAccountantRoleName, "teacher": repository.OrgTeacherRoleName, "student": repository.OrgStudentRoleName,
	} {
		u := e.user(key)
		e.grantOrgRole(u, e.orgA, e.roleNamed(e.orgA, role))
		e.a[key] = u
	}
	e.ownerB = e.user("owner-b")
	e.grantOrgRole(e.ownerB, e.orgB, e.roleNamed(e.orgB, repository.OrgOwnerRoleName))
	e.outsider = e.user("outsider")
	return e
}

func (e *orgStaffEnv) actor(u model.User) OrgActor { return OrgActor{UserID: u.ID} }

// member: người dùng mới là thành viên active của tổ chức org (vai ORG_TEACHER).
func (e *orgStaffEnv) member(org model.Organization) model.User {
	e.t.Helper()
	u := e.user("member")
	e.grantOrgRole(u, org, e.roleNamed(org, repository.OrgTeacherRoleName))
	return u
}

func (e *orgStaffEnv) staffSvc() *OrgStaffService {
	return NewOrgStaffService(repository.NewOrgStaffRepository(e.db), e.classRepo, e.checker)
}

// profile tạo thẳng hồ sơ nhân sự (không qua service) cho user trong org.
func (e *orgStaffEnv) profile(org model.Organization, u model.User) model.OrgStaffProfile {
	e.t.Helper()
	p := model.OrgStaffProfile{OrganizationID: org.ID, UserID: u.ID, Status: model.OrgStaffActive}
	mustCreate(e.t, e.db, &p)
	return p
}

// orgLockedGate: cổng phí sàn giả, chỉ trả lời "tổ chức đang khoá" (service nhận qua orgLockChecker).
type orgLockedGate struct {
	PartnerGate
	locked map[uuid.UUID]bool
}

func (g orgLockedGate) OwnerLocked(_ context.Context, _ string, id uuid.UUID) (bool, *time.Time) {
	return g.locked[id], nil
}

func orgLockedCtx(orgs ...model.Organization) context.Context {
	g := orgLockedGate{locked: map[uuid.UUID]bool{}}
	for _, o := range orgs {
		g.locked[o.ID] = true
	}
	return WithPartnerGate(context.Background(), g)
}

// orgWantErr: err phải là lỗi nghiệp vụ want (errors.Is trên con trỏ KnownError).
func orgWantErr(t *testing.T, label string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: err = %v, muốn %v", label, err, want)
	}
}

func orgNoErr(t *testing.T, label string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}
