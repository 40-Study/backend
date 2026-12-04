package handler

// GD0 B0c: AuditLogHandler.List/Actions dùng chung cho route admin và route tổ chức. Route có :organization_id thì tổ chức
// lấy từ URL (client không ghi đè được bằng query), /actions trả danh sách mã của tổ chức.

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

type orgAuditSvcSpy struct {
	service.AuditLogServiceInterface
	adminCalls int
	orgID      uuid.UUID
	orgFilter  dto.AuditLogFilterDTO
}

func (s *orgAuditSvcSpy) List(context.Context, dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error) {
	s.adminCalls++
	return dto.NewAuditLogListDTO(nil, 0, 1, 20), nil
}

func (s *orgAuditSvcSpy) ListForOrganization(_ context.Context, orgID uuid.UUID, q dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error) {
	s.orgID, s.orgFilter = orgID, q
	return dto.NewAuditLogListDTO(nil, 0, 1, 20), nil
}

func (s *orgAuditSvcSpy) Actions() []string    { return []string{"user.lock"} }
func (s *orgAuditSvcSpy) OrgActions() []string { return []string{"org_role.create"} }

func TestAuditLogHandler_RouteToChucEpToChucTheoURL(t *testing.T) {
	spy := &orgAuditSvcSpy{}
	h := NewAuditLogHandler(spy)
	app := fiber.New()
	app.Get("/admin/audit-logs", h.List)
	app.Get("/admin/audit-logs/actions", h.Actions)
	app.Get("/organizations/:organization_id/audit-logs", h.List)
	app.Get("/organizations/:organization_id/audit-logs/actions", h.Actions)

	get := func(path string) (int, string) {
		resp, err := app.Test(httptest.NewRequest("GET", path, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(raw)
	}

	org, other := uuid.New(), uuid.New()
	if status, raw := get("/organizations/" + org.String() + "/audit-logs?organization_id=" + other.String() + "&action=org_role.create"); status != 200 {
		t.Fatalf("status %d %s", status, raw)
	}
	if spy.orgID != org || spy.orgFilter.Action != "org_role.create" || spy.adminCalls != 0 {
		t.Fatalf("muốn ListForOrganization(%s), có org=%s filter=%+v adminCalls=%d", org, spy.orgID, spy.orgFilter, spy.adminCalls)
	}
	if status, _ := get("/organizations/not-a-uuid/audit-logs"); status != fiber.StatusBadRequest {
		t.Fatalf("organization_id sai định dạng: %d, muốn 400", status)
	}
	if status, _ := get("/admin/audit-logs"); status != 200 || spy.adminCalls != 1 {
		t.Fatalf("route admin phải gọi List: status %d calls %d", status, spy.adminCalls)
	}

	actions := func(path string) []string {
		_, raw := get(path)
		var body struct {
			Data []string `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			t.Fatal(err)
		}
		return body.Data
	}
	if got := actions("/organizations/" + org.String() + "/audit-logs/actions"); len(got) != 1 || got[0] != "org_role.create" {
		t.Fatalf("actions tổ chức = %v", got)
	}
	if got := actions("/admin/audit-logs/actions"); len(got) != 1 || got[0] != "user.lock" {
		t.Fatalf("actions admin = %v", got)
	}
}
