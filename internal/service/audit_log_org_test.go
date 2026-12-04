package service

// GD0 B0c: phần thuần của nhật ký tổ chức (repo giả) — Record chép organization_id, ListForOrganization ép bộ lọc tổ chức
// và chỉ nhận mã hành động thuộc model.OrgAuditActions.

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestAuditService_Record_ChepOrganizationID(t *testing.T) {
	repo := &auditFakeRepo{}
	svc := NewAuditLogService(repo)
	org := uuid.New()
	nilOrg := uuid.Nil
	for _, e := range []model.AuditEntry{
		{ActorID: uuid.New(), Action: model.AuditActionOrgRoleCreate, OrganizationID: &org},
		{ActorID: uuid.New(), Action: model.AuditActionUserLock},
		{ActorID: uuid.New(), Action: model.AuditActionUserLock, OrganizationID: &nilOrg},
	} {
		if err := svc.Record(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if got := repo.created[0].OrganizationID; got == nil || *got != org {
		t.Fatalf("dòng tổ chức: organization_id = %v, muốn %s", got, org)
	}
	if repo.created[1].OrganizationID != nil || repo.created[2].OrganizationID != nil {
		t.Fatalf("dòng không tổ chức (hoặc uuid.Nil) phải NULL: %v %v", repo.created[1].OrganizationID, repo.created[2].OrganizationID)
	}
}

func TestAuditService_ListForOrganization_EpToChucVaMaHanhDong(t *testing.T) {
	repo := &auditFakeRepo{}
	svc := NewAuditLogService(repo)
	org, actor := uuid.New(), uuid.New()
	_, err := svc.ListForOrganization(t.Context(), org, dto.AuditLogFilterDTO{
		Action: model.AuditActionOrgRoleCreate, ActorID: actor.String(), From: "2026-12-01", To: "2026-12-04",
	})
	if err != nil {
		t.Fatal(err)
	}
	f := repo.filter
	if f.OrganizationID == nil || *f.OrganizationID != org {
		t.Fatalf("bộ lọc tổ chức = %v, muốn %s", f.OrganizationID, org)
	}
	if f.Action != model.AuditActionOrgRoleCreate || f.ActorID == nil || *f.ActorID != actor || f.From == nil || f.To == nil {
		t.Fatalf("bộ lọc actor/action/ngày phải giữ nguyên: %+v", f)
	}

	// Mã hành động hệ thống (không ghi kèm tổ chức) là 400 trên nhật ký tổ chức.
	var bad *InvalidAuditFilterError
	if _, err := svc.ListForOrganization(t.Context(), org, dto.AuditLogFilterDTO{Action: model.AuditActionUserLock}); !errors.As(err, &bad) || bad.Field != "action" {
		t.Fatalf("action user.lock trên nhật ký tổ chức: err = %v, muốn InvalidAuditFilterError{action}", err)
	}
	if _, err := svc.ListForOrganization(t.Context(), uuid.Nil, dto.AuditLogFilterDTO{}); !errors.As(err, &bad) {
		t.Fatalf("tổ chức uuid.Nil: err = %v, muốn InvalidAuditFilterError", err)
	}

	// Danh sách admin không bị ép tổ chức.
	if _, err := svc.List(t.Context(), dto.AuditLogFilterDTO{}); err != nil {
		t.Fatal(err)
	}
	if repo.filter.OrganizationID != nil {
		t.Fatalf("GET /admin/audit-logs không được lọc theo tổ chức, có %v", repo.filter.OrganizationID)
	}
}

func TestOrgAuditActions_ThuocAuditActionsVaLaBanSao(t *testing.T) {
	for _, a := range model.OrgAuditActions {
		if !slices.Contains(model.AuditActions, a) {
			t.Errorf("%s nằm trong OrgAuditActions nhưng không có trong AuditActions", a)
		}
	}
	svc := NewAuditLogService(&auditFakeRepo{})
	got := svc.OrgActions()
	if !slices.Equal(got, model.OrgAuditActions) {
		t.Fatalf("OrgActions = %v", got)
	}
	got[0] = "x"
	if model.OrgAuditActions[0] == "x" {
		t.Fatal("OrgActions phải trả bản sao")
	}
}
