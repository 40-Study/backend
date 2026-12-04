package middleware

// GD0 B0c: AuditOrg gắn organization_id từ URL param đã phân quyền; Audit thường KHÔNG BAO GIỜ đọc active_org_id
// của token (hành động cá nhân lúc đang chọn tổ chức phải NULL); SetAuditOrganization do handler đặt.

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func auditOrgCall(t *testing.T, app *fiber.App, path string) int {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest("POST", path, nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

// withActorAndActiveOrg giả lập AuthMiddleware: có user_id và active_org_id (người gọi đang chọn một tổ chức).
func withActorAndActiveOrg(actor, activeOrg uuid.UUID) fiber.Handler {
	return func(c *fiber.Ctx) error {
		c.Locals("user_id", actor)
		c.Locals("active_org_id", activeOrg)
		return c.Next()
	}
}

func TestAuditOrg_GanToChucTuURLParam(t *testing.T) {
	spy, actor, activeOrg, urlOrg := &auditSpy{}, uuid.New(), uuid.New(), uuid.New()
	app := fiber.New()
	app.Post("/orgs/:organization_id/things/:id", withActorAndActiveOrg(actor, activeOrg),
		AuditOrg(spy, "thing.act", "thing", "id", "organization_id"), respond(200))
	if got := auditOrgCall(t, app, "/orgs/"+urlOrg.String()+"/things/t1"); got != 200 {
		t.Fatalf("status %d", got)
	}
	if len(spy.entries) != 1 {
		t.Fatalf("%d dòng, muốn 1", len(spy.entries))
	}
	e := spy.entries[0]
	if e.OrganizationID == nil || *e.OrganizationID != urlOrg {
		t.Fatalf("organization_id = %v, muốn tổ chức trên URL %s (không phải active org %s)", e.OrganizationID, urlOrg, activeOrg)
	}
	if e.TargetID != "t1" || e.Action != "thing.act" {
		t.Errorf("entry sai: %+v", e)
	}
}

func TestAuditOrg_ParamKhongPhaiUUIDThiKhongGanToChuc(t *testing.T) {
	spy := &auditSpy{}
	app := fiber.New()
	app.Post("/orgs/:organization_id/act", withActorAndActiveOrg(uuid.New(), uuid.New()),
		AuditOrg(spy, "thing.act", "thing", "", "organization_id"), respond(200))
	auditOrgCall(t, app, "/orgs/not-a-uuid/act")
	if len(spy.entries) != 1 || spy.entries[0].OrganizationID != nil {
		t.Fatalf("muốn 1 dòng không có tổ chức, có %+v", spy.entries)
	}
}

func TestAudit_HanhDongCaNhanKhiDangChonToChucGhiNull(t *testing.T) {
	spy := &auditSpy{}
	app := fiber.New()
	app.Post("/things/:id/act", withActorAndActiveOrg(uuid.New(), uuid.New()), Audit(spy, "thing.act", "thing", "id"), respond(200))
	auditOrgCall(t, app, "/things/x/act")
	if len(spy.entries) != 1 {
		t.Fatalf("%d dòng, muốn 1", len(spy.entries))
	}
	if spy.entries[0].OrganizationID != nil {
		t.Fatalf("Audit thường không được gắn tổ chức từ active_org_id của token, có %v", *spy.entries[0].OrganizationID)
	}
}

func TestSetAuditOrganization_HandlerDatToChuc(t *testing.T) {
	spy, org := &auditSpy{}, uuid.New()
	app := fiber.New()
	app.Post("/things/:id/act", withActorAndActiveOrg(uuid.New(), uuid.New()), Audit(spy, "thing.act", "thing", "id"),
		func(c *fiber.Ctx) error {
			SetAuditOrganization(c, uuid.Nil) // bỏ qua
			SetAuditOrganization(c, org)
			return c.SendStatus(200)
		})
	auditOrgCall(t, app, "/things/x/act")
	if len(spy.entries) != 1 || spy.entries[0].OrganizationID == nil || *spy.entries[0].OrganizationID != org {
		t.Fatalf("muốn organization_id = %s, có %+v", org, spy.entries)
	}

	// Không gắn middleware Audit: no-op, không panic.
	plain := fiber.New()
	plain.Post("/x", func(c *fiber.Ctx) error { SetAuditOrganization(c, org); return c.SendStatus(200) })
	if got := auditOrgCall(t, plain, "/x"); got != 200 {
		t.Fatalf("status %d", got)
	}
}

func TestAuditOrg_KhongGhiKhiThatBai(t *testing.T) {
	spy := &auditSpy{}
	app := fiber.New()
	app.Post("/orgs/:organization_id/act", withActorAndActiveOrg(uuid.New(), uuid.New()),
		AuditOrg(spy, "thing.act", "thing", "", "organization_id"), respond(403))
	auditOrgCall(t, app, "/orgs/"+uuid.NewString()+"/act")
	if len(spy.entries) != 0 {
		t.Fatalf("response 403 không được ghi, có %d dòng", len(spy.entries))
	}
}
