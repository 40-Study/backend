package handler

// GD0 B0c: handler /org-roles/* và gán/gỡ vai tổ chức gắn organization_id cho dòng nhật ký từ chính đối tượng (service là stub,
// middleware.Audit thật). Tra tổ chức lỗi thì dòng vẫn được ghi, không có tổ chức; thu hồi lấy tổ chức từ bản gán, không từ
// metadata tên.

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

type roleOrgTagStub struct {
	service.RoleServiceInterface
	org       uuid.UUID
	lookupErr error
}

func (s roleOrgTagStub) CreateRole(_ context.Context, _ *uuid.UUID, _ bool, req dto.CreateRoleDTO) (*dto.RoleResponseDTO, error) {
	org := req.OrganizationID
	return &dto.RoleResponseDTO{ID: uuid.New(), OrganizationID: &org}, nil
}
func (s roleOrgTagStub) UpdateRole(_ context.Context, id uuid.UUID, _ *uuid.UUID, _ bool, _ dto.UpdateRoleDTO) (*dto.RoleResponseDTO, error) {
	org := s.org
	return &dto.RoleResponseDTO{ID: id, OrganizationID: &org}, nil
}
func (roleOrgTagStub) DeleteRole(context.Context, uuid.UUID, *uuid.UUID, bool, bool) error {
	return nil
}
func (roleOrgTagStub) RestoreRole(context.Context, uuid.UUID, *uuid.UUID, bool) error { return nil }
func (roleOrgTagStub) AddPermissionsToRole(context.Context, uuid.UUID, *uuid.UUID, bool, dto.AddPermissionsToRoleDTO) error {
	return nil
}
func (roleOrgTagStub) SetRolePermissions(context.Context, uuid.UUID, *uuid.UUID, bool, dto.AddPermissionsToRoleDTO) error {
	return nil
}
func (roleOrgTagStub) RemovePermissionsFromRole(context.Context, uuid.UUID, *uuid.UUID, bool, dto.RemovePermissionsFromRoleDTO) error {
	return nil
}
func (s roleOrgTagStub) RoleOrganizationID(context.Context, uuid.UUID) (*uuid.UUID, error) {
	if s.lookupErr != nil {
		return nil, s.lookupErr
	}
	org := s.org
	return &org, nil
}

// runAudited chạy một request qua (actor, active org KHÁC) -> middleware.Audit -> handler, trả các dòng nhật ký.
func runAudited(t *testing.T, method, route, path, body string, h fiber.Handler) []model.AuditEntry {
	t.Helper()
	rec := &auditTargetSpy{}
	app := fiber.New()
	app.Add(method, route, func(c *fiber.Ctx) error {
		c.Locals("user_id", uuid.New())
		c.Locals("active_org_id", uuid.New()) // không bao giờ được dùng làm tổ chức của dòng nhật ký
		return c.Next()
	}, middleware.Audit(rec, "x.act", "x", ""), h)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode >= 300 {
		t.Fatalf("%s %s: status %d", method, path, resp.StatusCode)
	}
	return rec.entries
}

func TestRoleHandler_GanToChucChoNhatKy(t *testing.T) {
	org := uuid.New()
	roleID := uuid.NewString()
	perms := `{"permission_ids":["` + uuid.NewString() + `"]}`
	cases := []struct {
		name, method, route, path, body string
		pick                            func(h *RoleHandler) fiber.Handler
	}{
		{"create", "POST", "/org-roles", "/org-roles", `{"name":"Tro giang","organization_id":"` + org.String() + `"}`, func(h *RoleHandler) fiber.Handler { return h.CreateRole }},
		{"update", "PUT", "/org-roles/:id", "/org-roles/" + roleID, `{"description":"x"}`, func(h *RoleHandler) fiber.Handler { return h.UpdateRole }},
		{"delete", "DELETE", "/org-roles/:id", "/org-roles/" + roleID + "?hard_delete=true", "", func(h *RoleHandler) fiber.Handler { return h.DeleteRole }},
		{"restore", "PATCH", "/org-roles/:id/restore", "/org-roles/" + roleID + "/restore", "", func(h *RoleHandler) fiber.Handler { return h.RestoreRole }},
		{"add perms", "POST", "/org-roles/:id/permissions", "/org-roles/" + roleID + "/permissions", perms, func(h *RoleHandler) fiber.Handler { return h.AddPermissionsToRole }},
		{"set perms", "PUT", "/org-roles/:id/permissions", "/org-roles/" + roleID + "/permissions", perms, func(h *RoleHandler) fiber.Handler { return h.SetRolePermissions }},
		{"remove perms", "DELETE", "/org-roles/:id/permissions", "/org-roles/" + roleID + "/permissions", perms, func(h *RoleHandler) fiber.Handler { return h.RemovePermissionsFromRole }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewRoleHandler(roleOrgTagStub{org: org}, nil)
			entries := runAudited(t, tc.method, tc.route, tc.path, tc.body, tc.pick(h))
			if len(entries) != 1 || entries[0].OrganizationID == nil || *entries[0].OrganizationID != org {
				t.Fatalf("muốn 1 dòng có organization_id = %s (tổ chức của vai), có %+v", org, entries)
			}
		})
	}
	// Tra tổ chức lỗi: thao tác vẫn thành công, dòng vẫn ghi, không có tổ chức (và không lấy active org).
	for _, tc := range cases[2:] {
		t.Run(tc.name+" tra lỗi", func(t *testing.T) {
			h := NewRoleHandler(roleOrgTagStub{org: org, lookupErr: errors.New("db down")}, nil)
			entries := runAudited(t, tc.method, tc.route, tc.path, tc.body, tc.pick(h))
			if len(entries) != 1 || entries[0].OrganizationID != nil {
				t.Fatalf("muốn 1 dòng không có tổ chức, có %+v", entries)
			}
		})
	}
}

type memberOrgTagStub struct {
	orgMemberAuditStub
	assignmentOrg *uuid.UUID
	metaErr       error
}

func (s memberOrgTagStub) AssignmentOrganizationID(context.Context, uuid.UUID) (*uuid.UUID, error) {
	return s.assignmentOrg, nil
}
func (s memberOrgTagStub) OrgMemberAuditMeta(ctx context.Context, u, o uuid.UUID, r []uuid.UUID) (map[string]any, error) {
	if s.metaErr != nil {
		return nil, s.metaErr
	}
	return s.orgMemberAuditStub.OrgMemberAuditMeta(ctx, u, o, r)
}
func (s memberOrgTagStub) OrgAssignmentAuditMeta(ctx context.Context, id uuid.UUID) (map[string]any, error) {
	if s.metaErr != nil {
		return nil, s.metaErr
	}
	return s.orgMemberAuditStub.OrgAssignmentAuditMeta(ctx, id)
}

func TestUserOrgRoleHandler_GanToChucChoNhatKy(t *testing.T) {
	bodyOrg, assignmentOrg := uuid.New(), uuid.New()
	user := uuid.NewString()
	body := `{"organization_id":"` + bodyOrg.String() + `","role_ids":["` + uuid.NewString() + `"]}`
	metaErr := errors.New("meta down")

	for _, withMetaErr := range []bool{false, true} {
		stub := memberOrgTagStub{assignmentOrg: &assignmentOrg}
		if withMetaErr {
			stub.metaErr = metaErr // tổ chức không được phụ thuộc metadata tên
		}
		h := NewUserOrganizationRoleHandler(stub, nil)
		got := runAudited(t, "POST", "/users/:user_id/org-roles", "/users/"+user+"/org-roles", body, h.AssignOrgRolesToUser)
		if len(got) != 1 || got[0].OrganizationID == nil || *got[0].OrganizationID != bodyOrg {
			t.Fatalf("gán (metaErr=%v): muốn organization_id = %s, có %+v", withMetaErr, bodyOrg, got)
		}
		got = runAudited(t, "DELETE", "/users/:user_id/org-roles/:org_role_id", "/users/"+user+"/org-roles/"+uuid.NewString(), "", h.RevokeOrgRoleFromUser)
		if len(got) != 1 || got[0].OrganizationID == nil || *got[0].OrganizationID != assignmentOrg {
			t.Fatalf("thu hồi (metaErr=%v): muốn organization_id = %s (từ bản gán), có %+v", withMetaErr, assignmentOrg, got)
		}
	}

	// Bản gán không tra được: dòng thu hồi không có tổ chức.
	h := NewUserOrganizationRoleHandler(memberOrgTagStub{}, nil)
	got := runAudited(t, "DELETE", "/users/:user_id/org-roles/:org_role_id", "/users/"+user+"/org-roles/"+uuid.NewString(), "", h.RevokeOrgRoleFromUser)
	if len(got) != 1 || got[0].OrganizationID != nil {
		t.Fatalf("muốn dòng thu hồi không có tổ chức, có %+v", got)
	}
}
