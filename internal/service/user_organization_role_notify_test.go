package service

// Gán vai tổ chức phải báo người được gán (org_member_added), trừ khi tự gán cho chính mình. Dùng repo giả trong bộ nhớ nên
// không cần Postgres.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type captureOrgMemberNotifier struct {
	sent []dto.CreateNotificationDTO
	err  error
}

func (c *captureOrgMemberNotifier) SendNotification(req dto.CreateNotificationDTO) error {
	c.sent = append(c.sent, req)
	return c.err
}

// fakeUserLookup / fakeOrgLookup / fakeRoleLookup chỉ cài đúng phần AssignOrgRolesToUser đọc; gọi hàm khác sẽ panic (nil embed).
type fakeUserLookup struct {
	repository.UserRepositoryInterface
}

func (fakeUserLookup) FindUserByID(_ context.Context, id uuid.UUID) (*model.User, error) {
	u := &model.User{}
	u.ID = id
	return u, nil
}

type fakeOrgLookup struct {
	repository.OrganizationRepositoryInterface
	org *model.Organization
}

func (f fakeOrgLookup) GetOrganizationByID(context.Context, uuid.UUID) (*model.Organization, error) {
	return f.org, nil
}

type fakeRoleLookup struct {
	repository.RoleRepositoryInterface
	roles []model.Role
}

func (f fakeRoleLookup) GetRoleByIDs(_ context.Context, ids []uuid.UUID) ([]model.Role, error) {
	var out []model.Role
	for _, r := range f.roles {
		for _, id := range ids {
			if r.ID == id {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// fakeAssignmentStore: các vai đang active của một người trong một tổ chức.
type fakeAssignmentStore struct {
	repository.UserOrganizationRoleRepositoryInterface
	active map[uuid.UUID]bool
}

func (f *fakeAssignmentStore) FindByUserAndRoleIDsInOrg(_ context.Context, userID, orgID uuid.UUID, roleIDs []uuid.UUID) ([]model.UserOrganizationRole, error) {
	var out []model.UserOrganizationRole
	for _, id := range roleIDs {
		if f.active[id] {
			out = append(out, model.UserOrganizationRole{UserID: userID, OrganizationID: orgID, RoleID: id, Status: model.UserOrgRoleStatusActive})
		}
	}
	return out, nil
}

func (f *fakeAssignmentStore) AssignRolesWithTx(_ context.Context, _ []*model.UserOrganizationRole, toCreate []model.UserOrganizationRole) error {
	for _, r := range toCreate {
		f.active[r.RoleID] = true
	}
	return nil
}

func (f *fakeAssignmentStore) FindByUserAndOrganization(_ context.Context, userID, orgID uuid.UUID, _ string) ([]model.UserOrganizationRole, error) {
	var out []model.UserOrganizationRole
	for id := range f.active {
		out = append(out, model.UserOrganizationRole{UserID: userID, OrganizationID: orgID, RoleID: id, Status: model.UserOrgRoleStatusActive})
	}
	return out, nil
}

type orgNotifyFixture struct {
	svc              *UserOrganizationRoleService
	notifier         *captureOrgMemberNotifier
	org              model.Organization
	member, assigner uuid.UUID
	teacher, advisor model.Role
}

func newOrgNotifyFixture() *orgNotifyFixture {
	f := &orgNotifyFixture{notifier: &captureOrgMemberNotifier{}, member: uuid.New(), assigner: uuid.New()}
	f.org = model.Organization{Name: "Trường Thông báo"}
	f.org.ID = uuid.New()
	mkRole := func(name string) model.Role {
		r := model.Role{Name: name, Status: "active", OrganizationID: &f.org.ID}
		r.ID = uuid.New()
		return r
	}
	f.teacher, f.advisor = mkRole(repository.OrgTeacherRoleName), mkRole("Cố vấn")
	f.svc = NewUserOrganizationRoleService(&fakeAssignmentStore{active: map[uuid.UUID]bool{}}, fakeUserLookup{},
		fakeRoleLookup{roles: []model.Role{f.teacher, f.advisor}}, fakeOrgLookup{org: &f.org}, nil)
	f.svc.SetNotifier(f.notifier)
	return f
}

func (f *orgNotifyFixture) assign(target, by uuid.UUID, role model.Role) error {
	_, err := f.svc.AssignOrgRolesToUser(context.Background(), target,
		dto.AssignOrgRolesToUserDTO{OrganizationID: f.org.ID, RoleIDs: []uuid.UUID{role.ID}}, by, nil, true)
	return err
}

func TestAssignOrgRoles_NotifiesNewMemberThenExtraRole(t *testing.T) {
	f := newOrgNotifyFixture()

	if err := f.assign(f.member, f.assigner, f.teacher); err != nil {
		t.Fatal(err)
	}
	if len(f.notifier.sent) != 1 {
		t.Fatalf("thêm thành viên mới: %d thông báo, muốn 1", len(f.notifier.sent))
	}
	n := f.notifier.sent[0]
	if n.NotificationType != model.NotificationTypeOrgMemberAdded || len(n.UserIDs) != 1 || n.UserIDs[0] != f.member {
		t.Fatalf("loại/người nhận sai: %+v", n)
	}
	if want := `Bạn đã được thêm vào tổ chức "Trường Thông báo" với vai Giảng viên.`; n.Content != want {
		t.Errorf("nội dung = %q, muốn %q", n.Content, want)
	}
	if n.ReferenceType == nil || *n.ReferenceType != "organization" || n.ReferenceID == nil || *n.ReferenceID != f.org.ID {
		t.Errorf("tham chiếu phải là tổ chức: %v %v", n.ReferenceType, n.ReferenceID)
	}
	var data map[string]any
	if err := json.Unmarshal(n.Data, &data); err != nil || data["is_new_member"] != true || data["organization_id"] != f.org.ID.String() {
		t.Errorf("data = %s (%v)", n.Data, err)
	}
	if roles, _ := data["role_names"].([]any); len(roles) != 1 || roles[0] != repository.OrgTeacherRoleName {
		t.Errorf("data.role_names phải giữ tên vai gốc: %s", n.Data)
	}

	// Đã là thành viên, được cấp thêm vai: vẫn báo, lời văn khác, không còn "được thêm vào tổ chức".
	if err := f.assign(f.member, f.assigner, f.advisor); err != nil {
		t.Fatal(err)
	}
	if len(f.notifier.sent) != 2 {
		t.Fatalf("cấp thêm vai: %d thông báo, muốn 2", len(f.notifier.sent))
	}
	extra := f.notifier.sent[1]
	if want := `Bạn được cấp thêm vai Cố vấn trong tổ chức "Trường Thông báo".`; extra.Content != want || strings.Contains(extra.Title, "thêm vào tổ chức") {
		t.Errorf("cấp thêm vai: title %q, content %q", extra.Title, extra.Content)
	}
	if err := json.Unmarshal(extra.Data, &data); err != nil || data["is_new_member"] != false {
		t.Errorf("is_new_member phải false, data = %s (%v)", extra.Data, err)
	}
}

func TestAssignOrgRoles_NoNotificationForSelfOrRejectedAssignment(t *testing.T) {
	f := newOrgNotifyFixture()

	if err := f.assign(f.member, f.member, f.teacher); err != nil {
		t.Fatal(err)
	}
	if len(f.notifier.sent) != 0 {
		t.Fatalf("tự gán cho chính mình không được báo, nhận %+v", f.notifier.sent)
	}

	// Gán lại vai đang active bị từ chối: không có gì thay đổi nên không báo.
	if err := f.assign(f.member, f.assigner, f.teacher); !errors.Is(err, ErrOrgRoleAlreadyAssigned) {
		t.Fatalf("gán lại: err = %v, muốn ErrOrgRoleAlreadyAssigned", err)
	}
	if len(f.notifier.sent) != 0 {
		t.Fatalf("gán bị từ chối không được báo, nhận %+v", f.notifier.sent)
	}
}

func TestAssignOrgRoles_NotifierFailureDoesNotFailAssignment(t *testing.T) {
	f := newOrgNotifyFixture()
	f.notifier.err = errors.New("push down")
	if err := f.assign(f.member, f.assigner, f.teacher); err != nil {
		t.Fatalf("lỗi gửi thông báo làm hỏng việc gán: %v", err)
	}
	if len(f.notifier.sent) != 1 {
		t.Fatalf("vẫn phải thử gửi một lần, nhận %d", len(f.notifier.sent))
	}
}

func TestAssignOrgRoles_WithoutNotifierStillAssigns(t *testing.T) {
	f := newOrgNotifyFixture()
	f.svc.SetNotifier(nil)
	if err := f.assign(f.member, f.assigner, f.teacher); err != nil {
		t.Fatal(err)
	}
}

func TestOrgRoleViLabel(t *testing.T) {
	cases := map[string]string{"ORG_TEACHER": "Giảng viên", " org_admin ": "Quản trị tổ chức", "ORG_OWNER": "Chủ tổ chức", "Trợ giảng": "Trợ giảng"}
	for in, want := range cases {
		if got := orgRoleViLabel(in); got != want {
			t.Errorf("orgRoleViLabel(%q) = %q, muốn %q", in, got, want)
		}
	}
}
