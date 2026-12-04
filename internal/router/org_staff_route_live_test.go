package router

// (Postgres + route thật): hồ sơ nhân sự qua HTTP. Cổng RequireOrgAnyPermission theo tổ chức trên URL + tổ chức đang chọn
// trong token, ghi nhật ký tổ chức (organization_id, đối tượng), id sai định dạng, người ngoài / chủ tổ chức khác / giáo vụ.
//
// Bỏ RequireOrgAnyPermission ở route ghi thì ca giáo vụ 403 ĐỎ; bỏ AuditOrg thì ca nhật ký ĐỎ; thay tổ chức trên URL bằng tổ
// chức trong token thì ca chủ tổ chức B ĐỎ.

import (
	"context"
	"encoding/json"
	"fmt"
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

// orgStaffRouteEnv: hai tổ chức A, B (vai mặc định thật), router nhân sự + nhật ký thật, quản trị hệ thống SYSTEM_ADMIN.
type orgStaffRouteEnv struct {
	*gd0RouteEnv
	orgB  model.Organization
	audit *service.AuditLogService
}

func newOrgStaffRouteEnv(t *testing.T) *orgStaffRouteEnv {
	t.Helper()
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	e := &gd0RouteEnv{t: t, db: db, rdb: rdb,
		cfg: &config.Config{JWTSecret: "org-staff-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: time.Hour}}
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
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db),
		repository.NewUserOrganizationRoleRepository(db), repository.NewRoleRepository(db))
	audit := service.NewAuditLogService(repository.NewAuditLogRepository(db))
	classRepo := repository.NewClassRepository(db)

	e.app = fiber.New()
	api := e.app.Group("/api")
	staffSvc := service.NewOrgStaffService(repository.NewOrgStaffRepository(db), classRepo, pc)
	SetupOrgStaffRoutes(api, e.cfg, handler.NewOrgStaffHandler(staffSvc, pc), rdb, pc, audit)
	contractSvc := service.NewOrgContractService(repository.NewOrgContractRepository(db), repository.NewOrgStaffRepository(db), classRepo, pc,
		newRouteMemStore(), "private-bucket")
	SetupOrgContractRoutes(api, e.cfg, handler.NewOrgContractHandler(contractSvc, pc), rdb, pc, audit)

	e.orgA = model.Organization{Name: "Staff A " + uuid.NewString()[:6]}
	e.must(db.Create(&e.orgA).Error)
	orgB := model.Organization{Name: "Staff B " + uuid.NewString()[:6]}
	e.must(db.Create(&orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return &orgStaffRouteEnv{gd0RouteEnv: e, orgB: orgB, audit: audit}
}

// sysAdminToken: người có system role SYSTEM_ADMIN, token vai SYSTEM_ADMIN.
func (e *orgStaffRouteEnv) sysAdminToken() string {
	e.t.Helper()
	u := e.user("sysadmin")
	var sys model.SystemRole
	e.must(e.db.Where("name = ?", "SYSTEM_ADMIN").First(&sys).Error)
	e.must(e.db.Create(&model.UserSystemRole{UserID: u.ID, SystemRoleID: sys.ID, Status: model.UserSystemRoleStatusActive}).Error)
	return e.token(u, "SYSTEM_ADMIN", nil)
}

// orgActor: người giữ vai mặc định roleName của org, token vai đó đang chọn org.
func (e *orgStaffRouteEnv) orgActor(org model.Organization, roleName string) (model.User, string) {
	e.t.Helper()
	u := e.user(roleName)
	e.grant(u, org, e.role(org, roleName))
	return u, e.token(u, roleName, &org.ID)
}

func (e *orgStaffRouteEnv) auditRows(action string) []model.AuditLog {
	e.t.Helper()
	var rows []model.AuditLog
	e.must(e.db.Where("action = ?", action).Order("created_at").Find(&rows).Error)
	return rows
}

func dataID(t *testing.T, raw string) string {
	t.Helper()
	var b struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &b); err != nil || b.Data.ID == "" {
		t.Fatalf("không đọc được data.id từ %s (%v)", raw, err)
	}
	return b.Data.ID
}

func TestOrgStaffRoute_PhanQuyenVaNhatKy(t *testing.T) {
	e := newOrgStaffRouteEnv(t)
	a, b := e.orgA, e.orgB
	_, ownerTok := e.orgActor(a, repository.OrgOwnerRoleName)
	_, academicTok := e.orgActor(a, repository.OrgAcademicRoleName)
	_, accountantTok := e.orgActor(a, repository.OrgAccountantRoleName)
	_, teacherTok := e.orgActor(a, repository.OrgTeacherRoleName)
	_, ownerBTok := e.orgActor(b, repository.OrgOwnerRoleName)
	adminTok := e.sysAdminToken()
	member := e.user("member")
	e.grant(member, a, e.role(a, repository.OrgTeacherRoleName))
	base := fmt.Sprintf("/api/organizations/%s/staff", a.ID)
	body := fmt.Sprintf(`{"user_id":%q,"title":"Giảng viên","department":"Toán","joined_at":"2026-09-01"}`, member.ID)

	if st, _ := e.do("", "GET", base, ""); st != fiber.StatusUnauthorized {
		t.Fatalf("không token: %d", st)
	}
	// Đọc: chủ, giáo vụ, kế toán được; giảng viên và chủ tổ chức B thì không.
	for name, tok := range map[string]string{"owner": ownerTok, "academic": academicTok, "accountant": accountantTok, "admin": adminTok} {
		if st, raw := e.do(tok, "GET", base, ""); st != fiber.StatusOK {
			t.Errorf("%s GET: %d %s", name, st, raw)
		}
	}
	for name, tok := range map[string]string{"teacher": teacherTok, "owner-b": ownerBTok} {
		if st, _ := e.do(tok, "GET", base, ""); st != fiber.StatusForbidden {
			t.Errorf("%s GET: %d, muốn 403", name, st)
		}
	}
	// Ghi: giáo vụ / kế toán / giảng viên / chủ B bị chặn ở cổng.
	for name, tok := range map[string]string{"academic": academicTok, "accountant": accountantTok, "teacher": teacherTok, "owner-b": ownerBTok} {
		if st, _ := e.do(tok, "POST", base, body); st != fiber.StatusForbidden {
			t.Errorf("%s POST: %d, muốn 403", name, st)
		}
	}
	if n := len(e.auditRows(model.AuditActionStaffCreate)); n != 0 {
		t.Fatalf("request bị từ chối không được ghi nhật ký: %d dòng", n)
	}
	// Chủ A đang chọn tổ chức khác (hoặc không chọn) thì không dùng quyền A.
	owner2 := e.user("owner-two")
	e.grant(owner2, a, e.role(a, repository.OrgOwnerRoleName))
	if st, _ := e.do(e.token(owner2, repository.OrgOwnerRoleName, &b.ID), "GET", base, ""); st != fiber.StatusForbidden {
		t.Errorf("chủ A chọn tổ chức B: %d, muốn 403", st)
	}
	if st, _ := e.do(e.token(owner2, repository.OrgOwnerRoleName, nil), "GET", base, ""); st != fiber.StatusForbidden {
		t.Errorf("chủ A không chọn tổ chức: %d, muốn 403", st)
	}

	st, raw := e.do(ownerTok, "POST", base, body)
	if st != fiber.StatusCreated {
		t.Fatalf("owner POST: %d %s", st, raw)
	}
	id := dataID(t, raw)
	if st, _ := e.do(ownerTok, "POST", base, body); st != fiber.StatusConflict {
		t.Errorf("tạo trùng: %d, muốn 409", st)
	}
	if st, raw := e.do(ownerTok, "PUT", base+"/"+id, `{"title":"Trưởng bộ môn","status":"on_leave"}`); st != fiber.StatusOK {
		t.Fatalf("PUT: %d %s", st, raw)
	}
	if st, _ := e.do(ownerTok, "PUT", base+"/not-a-uuid", `{}`); st != fiber.StatusBadRequest {
		t.Errorf("id sai định dạng: %d, muốn 400", st)
	}
	if st, _ := e.do(ownerTok, "POST", base, `{bad json`); st != fiber.StatusBadRequest {
		t.Errorf("body hỏng: %d, muốn 400", st)
	}
	if st, _ := e.do(ownerBTok, "GET", fmt.Sprintf("/api/organizations/%s/staff/%s", b.ID, id), ""); st != fiber.StatusNotFound {
		t.Errorf("id hồ sơ A qua tổ chức B: %d, muốn 404", st)
	}
	if st, _ := e.do(adminTok, "DELETE", base+"/"+id, ""); st != fiber.StatusOK {
		t.Fatalf("admin DELETE: %d", st)
	}

	for action, want := range map[string]int{model.AuditActionStaffCreate: 1, model.AuditActionStaffUpdate: 1, model.AuditActionStaffDelete: 1} {
		rows := e.auditRows(action)
		if len(rows) != want {
			t.Fatalf("nhật ký %s: %d dòng, muốn %d", action, len(rows), want)
		}
		if rows[0].OrganizationID == nil || *rows[0].OrganizationID != a.ID || rows[0].TargetID == nil || *rows[0].TargetID != id {
			t.Errorf("nhật ký %s sai tổ chức / đối tượng: %+v", action, rows[0])
		}
	}
}
