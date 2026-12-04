package router

// GD0 B0c (Postgres + route thật): nhật ký hoạt động theo tổ chức.
//   - hành động tổ chức (/org-roles, gán/gỡ thành viên, PUT /organizations/:id) ghi organization_id;
//   - hành động cá nhân lúc đang chọn tổ chức ghi NULL (không suy từ token);
//   - GET /organizations/:organization_id/audit-logs chỉ trả dòng của tổ chức đó, query không ghi đè được tổ chức;
//   - chủ tổ chức A không đọc được nhật ký tổ chức B; ORG_ACADEMIC (không có ORG_AUDIT_VIEW) 403;
//   - GET /admin/audit-logs không đổi (thấy mọi dòng); bộ lọc actor/action/ngày dùng được;
//   - migration chạy hai lần không lỗi, cột + index (organization_id, created_at desc) tồn tại.

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/data"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
)

type orgAuditEnv struct {
	*gd0RouteEnv
	orgB model.Organization
}

func newOrgAuditEnv(t *testing.T) *orgAuditEnv {
	t.Helper()
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	e := &gd0RouteEnv{t: t, db: db, rdb: rdb,
		cfg: &config.Config{JWTSecret: "org-audit-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}}

	var all []model.Permission
	for _, n := range append(data.OrgPermissionNames(), "SYSTEM_SETTINGS_MANAGE") {
		p := model.Permission{Name: n}
		e.must(db.Create(&p).Error)
		all = append(all, p)
	}
	adminSys := model.SystemRole{Name: "SYSTEM_ADMIN", Status: "active"}
	e.must(db.Create(&adminSys).Error)
	for _, p := range all {
		e.must(db.Create(&model.SystemRolePermission{SystemRoleID: adminSys.ID, PermissionID: p.ID}).Error)
	}

	orgRepo := repository.NewOrganizationRepository(db)
	roleRepo := repository.NewRoleRepository(db)
	uorRepo := repository.NewUserOrganizationRoleRepository(db)
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db), uorRepo, roleRepo)
	uorSvc := service.NewUserOrganizationRoleService(uorRepo, repository.NewUserRepository(db), roleRepo, orgRepo, nil)
	auditSvc := service.NewAuditLogService(repository.NewAuditLogRepository(db))

	e.app = fiber.New()
	api := e.app.Group("/api")
	SetupOrganizationRoutes(api, e.cfg, handler.NewOrganizationHandler(service.NewOrganizationService(orgRepo)), rdb, pc, auditSvc)
	SetupUserOrganizationRoleRoutes(api, e.cfg, handler.NewUserOrganizationRoleHandler(uorSvc, pc), rdb, pc, auditSvc)
	SetupOrgRoleRoutes(api, e.cfg, handler.NewRoleHandler(service.NewRoleService(roleRepo, repository.NewPermissionRepository(db)), pc), rdb, pc, auditSvc)
	SetupAuditLogRoutes(api, e.cfg, handler.NewAuditLogHandler(auditSvc), rdb, pc)
	// Hành động "cá nhân" (route gắn Audit thường, không AuditOrg) để kiểm người gọi đang chọn tổ chức vẫn ghi NULL.
	api.Post("/test-personal/:id", middleware.AuthMiddleware(e.cfg, rdb), middleware.Audit(auditSvc, model.AuditActionUserLock, "user", "id"),
		func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	e.orgA = model.Organization{Name: "Audit A " + uuid.NewString()[:6]}
	e.must(db.Create(&e.orgA).Error)
	orgB := model.Organization{Name: "Audit B " + uuid.NewString()[:6]}
	e.must(db.Create(&orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return &orgAuditEnv{gd0RouteEnv: e, orgB: orgB}
}

type orgAuditListBody struct {
	Data struct {
		Items []struct {
			ID     uuid.UUID `json:"id"`
			Action string    `json:"action"`
		} `json:"items"`
		Total int64 `json:"total"`
	} `json:"data"`
}

func (e *orgAuditEnv) list(tok, path string) (int, orgAuditListBody, string) {
	e.t.Helper()
	status, raw := e.do(tok, "GET", path, "")
	var b orgAuditListBody
	if status == fiber.StatusOK {
		e.must(json.Unmarshal([]byte(raw), &b))
	}
	return status, b, raw
}

func ids(b orgAuditListBody) []string {
	out := make([]string, 0, len(b.Data.Items))
	for _, it := range b.Data.Items {
		out = append(out, it.ID.String())
	}
	sort.Strings(out)
	return out
}

func (e *orgAuditEnv) dbIDs(where string, args ...any) []string {
	e.t.Helper()
	var out []string
	e.must(e.db.Model(&model.AuditLog{}).Where(where, args...).Order("id").Pluck("id", &out).Error)
	sort.Strings(out)
	return out
}

func TestOrgAuditRoute_GhiVaDocTheoToChuc(t *testing.T) {
	e := newOrgAuditEnv(t)
	a, b := e.orgA, e.orgB
	ownerA, ownerB, orgAdminA, academicA, member, admin := e.user("ownerA"), e.user("ownerB"), e.user("orgadminA"), e.user("academicA"), e.user("member"), e.user("admin")
	e.grant(ownerA, a, e.role(a, repository.OrgOwnerRoleName))
	e.grant(ownerB, b, e.role(b, repository.OrgOwnerRoleName))
	e.grant(orgAdminA, a, e.role(a, repository.OrgAdminRoleName))
	e.grant(academicA, a, e.role(a, repository.OrgAcademicRoleName))
	var sys model.SystemRole
	e.must(e.db.Where("name = ?", "SYSTEM_ADMIN").First(&sys).Error)
	e.must(e.db.Create(&model.UserSystemRole{UserID: admin.ID, SystemRoleID: sys.ID, Status: model.UserSystemRoleStatusActive}).Error)

	ownerATok := e.token(ownerA, "ORG_OWNER", &a.ID)
	ownerBTok := e.token(ownerB, "ORG_OWNER", &b.ID)
	orgAdminATok := e.token(orgAdminA, repository.OrgAdminRoleName, &a.ID)
	academicATok := e.token(academicA, repository.OrgAcademicRoleName, &a.ID)
	sysTok := e.token(admin, "SYSTEM_ADMIN", nil)

	mustOK := func(name string, status int, raw string) {
		t.Helper()
		if status != fiber.StatusOK && status != fiber.StatusCreated {
			t.Fatalf("%s: %d %s", name, status, raw)
		}
	}

	// --- Ghi: hành động tổ chức A do chủ A ---
	status, raw := e.do(ownerATok, "PUT", "/api/organizations/"+a.ID.String(), `{"description":"Mô tả A"}`)
	mustOK("chủ A sửa hồ sơ", status, raw)
	status, raw = e.do(ownerATok, "POST", "/api/org-roles", fmt.Sprintf(`{"name":"Tro giang","organization_id":%q}`, a.ID))
	mustOK("chủ A tạo vai", status, raw)
	var created struct {
		Data struct {
			ID uuid.UUID `json:"id"`
		} `json:"data"`
	}
	e.must(json.Unmarshal([]byte(raw), &created))
	roleID := created.Data.ID.String()
	status, raw = e.do(ownerATok, "PUT", "/api/org-roles/"+roleID, `{"description":"Trợ giảng"}`)
	mustOK("chủ A sửa vai", status, raw)
	var perm model.Permission
	e.must(e.db.Where("name = ?", "ORG_COURSES_VIEW").First(&perm).Error)
	status, raw = e.do(ownerATok, "PUT", "/api/org-roles/"+roleID+"/permissions", fmt.Sprintf(`{"permission_ids":[%q]}`, perm.ID))
	mustOK("chủ A đổi quyền vai", status, raw)
	status, raw = e.do(ownerATok, "POST", "/api/users/"+member.ID.String()+"/org-roles", fmt.Sprintf(`{"organization_id":%q,"role_ids":[%q]}`, a.ID, roleID))
	mustOK("chủ A gán thành viên", status, raw)
	var uor model.UserOrganizationRole
	e.must(e.db.Where("user_id = ? AND role_id = ?", member.ID, roleID).First(&uor).Error)
	status, raw = e.do(ownerATok, "DELETE", "/api/users/"+member.ID.String()+"/org-roles/"+uor.ID.String(), "")
	mustOK("chủ A gỡ thành viên", status, raw)
	// Xoá cứng: tổ chức phải được tra TRƯỚC khi role biến mất.
	status, raw = e.do(ownerATok, "DELETE", "/api/org-roles/"+roleID+"?hard_delete=true", "")
	mustOK("chủ A xoá cứng vai", status, raw)

	// --- Ghi: tổ chức B, và hành động cá nhân của chủ A lúc đang chọn A ---
	status, raw = e.do(ownerBTok, "PUT", "/api/organizations/"+b.ID.String(), `{"description":"Mô tả B"}`)
	mustOK("chủ B sửa hồ sơ", status, raw)
	status, raw = e.do(ownerATok, "POST", "/api/test-personal/"+ownerA.ID.String(), "")
	mustOK("hành động cá nhân", status, raw)

	// Thao tác bị từ chối không được ghi: chủ A sửa hồ sơ B.
	if status, raw := e.do(ownerATok, "PUT", "/api/organizations/"+b.ID.String(), `{"description":"x"}`); status != fiber.StatusForbidden {
		t.Fatalf("chủ A sửa hồ sơ B: %d %s, muốn 403", status, raw)
	}

	// --- Kiểm DB ---
	wantA := []string{
		model.AuditActionOrganizationUpdate, model.AuditActionOrgRoleCreate, model.AuditActionOrgRoleUpdate,
		model.AuditActionOrgRolePermissions, model.AuditActionUserOrgRoleAssign, model.AuditActionUserOrgRoleRevoke,
		model.AuditActionOrgRoleDelete,
	}
	var rowsA []model.AuditLog
	e.must(e.db.Where("organization_id = ?", a.ID).Order("created_at").Find(&rowsA).Error)
	var gotA []string
	for _, r := range rowsA {
		gotA = append(gotA, r.Action)
	}
	sortedWant, sortedGot := slices.Clone(wantA), slices.Clone(gotA)
	sort.Strings(sortedWant)
	sort.Strings(sortedGot)
	if !slices.Equal(sortedWant, sortedGot) {
		t.Fatalf("dòng tổ chức A = %v, muốn %v", gotA, wantA)
	}
	var personal model.AuditLog
	e.must(e.db.Where("action = ? AND actor_id = ?", model.AuditActionUserLock, ownerA.ID).First(&personal).Error)
	if personal.OrganizationID != nil {
		t.Fatalf("hành động cá nhân lúc đang chọn tổ chức A phải NULL, có %s", *personal.OrganizationID)
	}
	if n := len(e.dbIDs("organization_id = ?", b.ID)); n != 1 {
		t.Fatalf("tổ chức B: %d dòng, muốn 1", n)
	}

	// --- Đọc: nhật ký tổ chức ---
	pathA := "/api/organizations/" + a.ID.String() + "/audit-logs"
	pathB := "/api/organizations/" + b.ID.String() + "/audit-logs"
	idsA, idsB, idsAll := e.dbIDs("organization_id = ?", a.ID), e.dbIDs("organization_id = ?", b.ID), e.dbIDs("1 = 1")

	for name, tok := range map[string]string{"ORG_OWNER": ownerATok, "ORG_ADMIN": orgAdminATok, "SYSTEM_ADMIN": sysTok} {
		status, body, raw := e.list(tok, pathA+"?page_size=100")
		if status != fiber.StatusOK {
			t.Fatalf("%s đọc nhật ký A: %d %s", name, status, raw)
		}
		if got := ids(body); !slices.Equal(got, idsA) || body.Data.Total != int64(len(idsA)) {
			t.Fatalf("%s đọc nhật ký A: %v (total %d), muốn %v", name, got, body.Data.Total, idsA)
		}
	}
	// Query organization_id không ghi đè được tổ chức trên URL.
	if _, body, _ := e.list(ownerATok, pathA+"?page_size=100&organization_id="+b.ID.String()); !slices.Equal(ids(body), idsA) {
		t.Fatalf("query organization_id=B ghi đè được bộ lọc: %v", ids(body))
	}
	// Chủ A không đọc được B (kể cả /actions); ORG_ACADEMIC không có ORG_AUDIT_VIEW.
	for _, p := range []string{pathB, pathB + "/actions"} {
		if status, raw := e.do(ownerATok, "GET", p, ""); status != fiber.StatusForbidden && status != fiber.StatusNotFound {
			t.Fatalf("chủ A đọc %s: %d %s, muốn 403/404", p, status, raw)
		}
	}
	for _, p := range []string{pathA, pathA + "/actions"} {
		if status, raw := e.do(academicATok, "GET", p, ""); status != fiber.StatusForbidden {
			t.Fatalf("ORG_ACADEMIC đọc %s: %d %s, muốn 403", p, status, raw)
		}
	}
	// Chủ B đọc B; quản trị hệ thống đọc B.
	for name, tok := range map[string]string{"chủ B": ownerBTok, "admin": sysTok} {
		if status, body, raw := e.list(tok, pathB); status != fiber.StatusOK || !slices.Equal(ids(body), idsB) {
			t.Fatalf("%s đọc nhật ký B: %d %v %s, muốn %v", name, status, ids(body), raw, idsB)
		}
	}

	// GET /admin/audit-logs không đổi: thấy mọi dòng (A, B, NULL); chủ tổ chức không vào được.
	if status, body, raw := e.list(sysTok, "/api/admin/audit-logs?page_size=100"); status != fiber.StatusOK || !slices.Equal(ids(body), idsAll) {
		t.Fatalf("admin audit-logs: %d %v %s, muốn %v", status, ids(body), raw, idsAll)
	}
	if status, raw := e.do(ownerATok, "GET", "/api/admin/audit-logs", ""); status != fiber.StatusForbidden {
		t.Fatalf("chủ A vào /admin/audit-logs: %d %s, muốn 403", status, raw)
	}

	// --- Bộ lọc ---
	vn := time.FixedZone("ICT", 7*3600)
	today := time.Now().In(vn).Format("2006-01-02")
	tomorrow := time.Now().In(vn).AddDate(0, 0, 1).Format("2006-01-02")
	yesterday := time.Now().In(vn).AddDate(0, 0, -1).Format("2006-01-02")
	filterCases := []struct {
		query string
		want  int
	}{
		{"action=" + model.AuditActionOrgRoleCreate, 1},
		{"action=" + model.AuditActionOrgRolePermissions, 1},
		{"actor_id=" + ownerA.ID.String(), len(idsA)},
		{"actor_id=" + ownerB.ID.String(), 0},
		{"from=" + today + "&to=" + today, len(idsA)},
		{"from=" + tomorrow, 0},
		{"to=" + yesterday, 0},
		{"page_size=2", 2},
	}
	for _, fc := range filterCases {
		status, body, raw := e.list(ownerATok, pathA+"?"+fc.query)
		if status != fiber.StatusOK || len(body.Data.Items) != fc.want {
			t.Errorf("lọc %s: %d, %d dòng %s, muốn %d", fc.query, status, len(body.Data.Items), raw, fc.want)
		}
	}
	// Mã hành động không thuộc nhật ký tổ chức: 400.
	if status, raw := e.do(ownerATok, "GET", pathA+"?action="+model.AuditActionUserLock, ""); status != fiber.StatusBadRequest {
		t.Errorf("lọc action=user.lock trên nhật ký tổ chức: %d %s, muốn 400", status, raw)
	}

	// --- Che người ngoài tổ chức ---
	// Quản trị hệ thống (không là thành viên A) sửa hồ sơ A; một dòng (thu hồi, không phải gán) của A có đối tượng là người
	// chưa từng có bản gán trong A. Dòng GÁN thành công thì chứng minh người đó từng là thành viên, nên không dùng ở đây.
	status, raw = e.do(sysTok, "PUT", "/api/organizations/"+a.ID.String(), `{"description":"Admin sửa"}`)
	mustOK("admin sửa hồ sơ A", status, raw)
	outsider := e.user("outsider")
	e.must(e.db.Create(&model.AuditLog{ActorID: ownerA.ID, OrganizationID: &a.ID, Action: model.AuditActionUserOrgRoleRevoke,
		TargetType: "user", TargetID: func() *string { s := outsider.ID.String(); return &s }(), StatusCode: 200,
		Metadata: []byte(`{"target_user_id":"` + outsider.ID.String() + `","target_user_name":"Người ngoài","target_name":"Người ngoài"}`)}).Error)
	type maskedItem struct {
		Action string `json:"action"`
		Actor  *struct {
			ID    *uuid.UUID `json:"id"`
			Name  string     `json:"name"`
			Email string     `json:"email"`
		} `json:"actor"`
		TargetID     *string        `json:"target_id"`
		IP           *string        `json:"ip"`
		Metadata     map[string]any `json:"metadata"`
		ActorMasked  *bool          `json:"actor_masked"`
		TargetMasked *bool          `json:"target_masked"`
	}
	isID := func(p *uuid.UUID, id uuid.UUID) bool { return p != nil && *p == id }
	readItems := func(tok, path string) []maskedItem {
		t.Helper()
		status, raw := e.do(tok, "GET", path, "")
		if status != fiber.StatusOK {
			t.Fatalf("GET %s: %d %s", path, status, raw)
		}
		var body struct {
			Data struct {
				Items []maskedItem `json:"items"`
			} `json:"data"`
		}
		e.must(json.Unmarshal([]byte(raw), &body))
		return body.Data.Items
	}
	sawAdmin, sawOutsider, sawMember := false, false, false
	for _, it := range readItems(ownerATok, pathA+"?page_size=100") {
		if it.Action == model.AuditActionOrganizationUpdate && it.ActorMasked != nil && *it.ActorMasked {
			sawAdmin = true
			if it.Actor == nil || it.Actor.ID != nil || it.Actor.Name != "Quản trị hệ thống" || it.Actor.Email != "" || it.IP != nil {
				t.Errorf("admin (ngoài tổ chức) trong nhật ký tổ chức phải bị che, kể cả id: %+v ip=%v", it.Actor, it.IP)
			}
		}
		if it.Actor != nil && isID(it.Actor.ID, admin.ID) {
			t.Errorf("id của quản trị hệ thống lộ trong nhật ký tổ chức: %+v", *it.Actor)
		}
		if it.Actor != nil && isID(it.Actor.ID, ownerA.ID) && (it.Actor.Email != ownerA.Email || it.ActorMasked != nil) {
			t.Errorf("chủ A là thành viên, email phải hiện, không gắn cờ che: %+v", *it.Actor)
		}
		if it.Action == model.AuditActionUserOrgRoleRevoke && it.TargetMasked != nil && *it.TargetMasked {
			sawOutsider = true
			if it.TargetID != nil || it.Metadata["target_user_id"] != nil {
				t.Errorf("id người ngoài tổ chức lộ: target_id=%v meta=%v", it.TargetID, it.Metadata)
			}
			if _, ok := it.Metadata["target_user_name"]; ok {
				t.Errorf("tên người ngoài tổ chức lộ: %v", it.Metadata)
			}
			if _, ok := it.Metadata["target_name"]; ok {
				t.Errorf("target_name người ngoài tổ chức lộ: %v", it.Metadata)
			}
		}
		if it.Action == model.AuditActionUserOrgRoleAssign && it.TargetID != nil && *it.TargetID == member.ID.String() {
			sawMember = true
			if it.Metadata["target_user_name"] == nil {
				t.Errorf("thành viên (từng được gán) phải giữ tên: %v", it.Metadata)
			}
		}
	}
	if !sawAdmin || !sawOutsider || !sawMember {
		t.Fatalf("thiếu dòng kiểm che: admin=%v outsider=%v member=%v", sawAdmin, sawOutsider, sawMember)
	}
	// Nhật ký admin không che.
	// Lọc actor_id của người ngoài (admin) trên nhật ký tổ chức: rỗng, không dò được id.
	if items := readItems(ownerATok, pathA+"?actor_id="+admin.ID.String()); len(items) != 0 {
		t.Errorf("lọc actor_id=admin trên nhật ký tổ chức trả %d dòng, muốn 0", len(items))
	}
	sawAdminInAdminList := false
	for _, it := range readItems(sysTok, "/api/admin/audit-logs?page_size=100") {
		if it.ActorMasked != nil || it.TargetMasked != nil {
			t.Errorf("GET /admin/audit-logs không được gắn cờ che: %+v", it)
		}
		if it.Actor != nil && isID(it.Actor.ID, admin.ID) {
			sawAdminInAdminList = true
		}
		if it.Actor != nil && isID(it.Actor.ID, admin.ID) && it.Actor.Email != admin.Email {
			t.Errorf("GET /admin/audit-logs không được che: %+v", *it.Actor)
		}
		if it.TargetID != nil && *it.TargetID == outsider.ID.String() && it.Metadata["target_user_name"] != "Người ngoài" {
			t.Errorf("GET /admin/audit-logs không được bỏ tên: %v", it.Metadata)
		}
	}
	if !sawAdminInAdminList {
		t.Error("GET /admin/audit-logs phải giữ id của quản trị hệ thống")
	}

	// --- /actions ---
	status, raw = e.do(ownerATok, "GET", pathA+"/actions", "")
	var acts struct {
		Data []string `json:"data"`
	}
	e.must(json.Unmarshal([]byte(raw), &acts))
	if status != fiber.StatusOK || !slices.Equal(acts.Data, model.OrgAuditActions) {
		t.Fatalf("actions tổ chức: %d %v, muốn %v", status, acts.Data, model.OrgAuditActions)
	}
}

func TestAuditLogMigration_ToChucIdempotent(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate lần 2: %v", err)
	}
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatalf("AutoMigrate AuditLog lần 3: %v", err)
	}
	if !db.Migrator().HasColumn(&model.AuditLog{}, "organization_id") {
		t.Fatal("thiếu cột audit_logs.organization_id")
	}
	var nullable string
	if err := db.Raw(`SELECT is_nullable FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'audit_logs' AND column_name = 'organization_id'`).Scan(&nullable).Error; err != nil {
		t.Fatal(err)
	}
	if nullable != "YES" {
		t.Fatalf("organization_id phải nullable, is_nullable = %q", nullable)
	}
	var defs []string
	if err := db.Raw(`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() AND indexname = 'idx_audit_logs_org_created'`).Scan(&defs).Error; err != nil {
		t.Fatal(err)
	}
	if len(defs) != 1 {
		t.Fatalf("idx_audit_logs_org_created: %d index, muốn 1", len(defs))
	}
	if want := "(organization_id, created_at DESC)"; !strings.Contains(defs[0], want) {
		t.Fatalf("indexdef = %s, muốn chứa %s", defs[0], want)
	}
	assertValid := func(when string) {
		t.Helper()
		var valid []bool
		if err := db.Raw(`SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_namespace n ON n.oid = c.relnamespace
			WHERE c.relname = 'idx_audit_logs_org_created' AND n.nspname = current_schema()`).Scan(&valid).Error; err != nil {
			t.Fatal(err)
		}
		if len(valid) != 1 || !valid[0] {
			t.Fatalf("%s: index phải có đúng 1 và hợp lệ, có %v", when, valid)
		}
	}
	assertValid("sau 2 lần migrate")

	// DB cũ: bảng audit_logs đã có dữ liệu, chưa có cột/index -> bước trước AutoMigrate thêm cột, bước sau tạo index.
	if err := db.Exec(`DROP INDEX idx_audit_logs_org_created`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`ALTER TABLE audit_logs DROP COLUMN organization_id`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO audit_logs (actor_id, action, target_type, status_code, created_at) VALUES (gen_random_uuid(), 'user.lock', 'user', 200, now())`).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate trên DB cũ: %v", err)
	}
	var nulls int64
	if err := db.Raw(`SELECT count(*) FROM audit_logs WHERE organization_id IS NULL`).Scan(&nulls).Error; err != nil {
		t.Fatal(err)
	}
	if nulls != 1 {
		t.Fatalf("dòng cũ phải giữ organization_id NULL (không backfill), có %d dòng NULL", nulls)
	}
	assertValid("sau migrate DB cũ")

	// Index INVALID (CREATE INDEX CONCURRENTLY bị ngắt giữa chừng) -> drop và tạo lại. Đánh dấu invalid cần superuser.
	var super bool
	if err := db.Raw(`SELECT rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&super).Error; err != nil {
		t.Fatal(err)
	}
	if !super {
		t.Log("không phải superuser: bỏ qua nhánh index INVALID")
		return
	}
	if err := db.Exec(`UPDATE pg_index SET indisvalid = false WHERE indexrelid = 'idx_audit_logs_org_created'::regclass`).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate khi index INVALID: %v", err)
	}
	assertValid("sau migrate với index INVALID")
}
