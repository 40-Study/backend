package router

// ORG-1.6 / ORG-1.7 (Postgres + route thật): chi nhánh, phòng học và lịch tổng của tổ chức. Vai mặc định của tổ chức (backfill) cho
// ORG_OWNER / ORG_ADMIN / ORG_ACADEMIC; ORG_ACCOUNTANT / ORG_TEACHER / người ngoài / tổ chức khác bị chặn; vai chỉ-xem đọc được,
// không ghi được. Khoá phí sàn (chỉ đọc) kiểm ở platform_fee_lock_inventory_test.go cho mọi route ghi mới.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type facilityEnv struct {
	*gd0RouteEnv
	orgB                                                          model.Organization
	owner, admin, academic, accountant, teacher, outsider, viewer string // token
	ownerB                                                        string
}

func newFacilityEnv(t *testing.T) *facilityEnv {
	t.Helper()
	g := newGD0RouteEnv(t)
	e := &facilityEnv{gd0RouteEnv: g}
	a := g.orgA
	e.orgB = model.Organization{Name: "Facility B " + uuid.NewString()[:6]}
	g.must(g.db.Create(&e.orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(t.Context(), g.db); err != nil {
		t.Fatal(err)
	}
	tok := func(name string, org model.Organization, role string, orgID *uuid.UUID) string {
		u := g.user(name)
		g.grant(u, org, g.role(org, role))
		return g.token(u, role, orgID)
	}
	e.owner = tok("owner", a, repository.OrgOwnerRoleName, &a.ID)
	e.admin = tok("orgadmin", a, repository.OrgAdminRoleName, &a.ID)
	e.academic = tok("academic", a, repository.OrgAcademicRoleName, &a.ID)
	e.accountant = tok("accountant", a, repository.OrgAccountantRoleName, &a.ID)
	e.teacher = tok("teacher", a, repository.OrgTeacherRoleName, &a.ID)
	e.ownerB = tok("ownerb", e.orgB, repository.OrgOwnerRoleName, &e.orgB.ID)
	e.outsider = g.token(g.user("outsider"), "STUDENT", nil)
	// Vai chỉ ORG_CLASSES_VIEW: đọc được chi nhánh/phòng và lịch tổng, không ghi được.
	view := model.Permission{}
	g.must(g.db.Where("name = ?", "ORG_CLASSES_VIEW").First(&view).Error)
	vr := model.Role{Name: "XEM_LOP", OrganizationID: &a.ID, Status: "active"}
	g.must(g.db.Create(&vr).Error)
	g.must(g.db.Create(&model.RolePermission{RoleID: vr.ID, PermissionID: view.ID}).Error)
	vu := g.user("viewer")
	g.grant(vu, a, vr)
	e.viewer = g.token(vu, vr.Name, &a.ID)

	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(g.db), repository.NewSystemRoleRepository(g.db),
		repository.NewUserOrganizationRoleRepository(g.db), repository.NewRoleRepository(g.db))
	rooms := repository.NewOrgBranchRoomRepository(g.db)
	conflicts := service.NewOrgScheduleService(repository.NewOrgScheduleRepository(g.db), repository.NewTeacherRepository(g.db))
	classRepo, courseRepo := repository.NewClassRepository(g.db), repository.NewCourseRepository(g.db)
	classSvc := service.NewClassService(classRepo, courseRepo, repository.NewTeacherRepository(g.db), repository.NewStudentRepository(g.db), nil).
		WithAuthorizer(pc).WithRoomLookup(rooms)
	schedSvc := service.NewScheduleService(repository.NewScheduleRepository(g.db), classRepo, courseRepo, nil, nil).
		WithAuthorizer(pc).WithOrgRooms(rooms, conflicts)
	api := g.app.Group("/api")
	SetupOrgFacilityRoutes(api, g.cfg, handler.NewOrgBranchRoomHandler(service.NewOrgBranchRoomService(rooms)), handler.NewOrgScheduleHandler(conflicts), g.rdb, pc)
	SetupClassRoutes(api, g.cfg, handler.NewClassHandler(classSvc, pc), handler.NewAttendanceHandler(service.NewAttendanceService(repository.NewAttendanceRepository(g.db), classRepo, courseRepo).WithAuthorizer(pc), pc), g.rdb, pc)
	SetupScheduleRoutes(api, g.cfg, handler.NewScheduleHandler(schedSvc, pc), g.rdb)
	return e
}

func (e *facilityEnv) req(tok, method, path string, body any) (int, string) {
	e.t.Helper()
	raw := ""
	if body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	return e.do(tok, method, path, raw)
}

func idOf(t *testing.T, raw string) string {
	t.Helper()
	var b struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &b); err != nil || b.Data.ID == "" {
		t.Fatalf("không đọc được id từ %s", raw)
	}
	return b.Data.ID
}

func TestOrgFacility_PhanQuyenChiNhanhVaPhong(t *testing.T) {
	e := newFacilityEnv(t)
	base := "/api/organizations/" + e.orgA.ID.String()
	basePath := base + "/branches"

	writers := map[string]string{"ORG_OWNER": e.owner, "ORG_ADMIN": e.admin, "ORG_ACADEMIC": e.academic}
	for name, tok := range writers {
		if status, raw := e.req(tok, "POST", basePath, map[string]any{"name": "CS " + name}); status != fiber.StatusCreated {
			t.Errorf("%s tạo chi nhánh: %d %s, muốn 201", name, status, raw)
		}
	}
	denied := map[string]string{"ORG_ACCOUNTANT": e.accountant, "ORG_TEACHER": e.teacher, "viewer": e.viewer, "người ngoài": e.outsider, "chủ tổ chức B": e.ownerB}
	for name, tok := range denied {
		if status, raw := e.req(tok, "POST", basePath, map[string]any{"name": "Lậu"}); status != fiber.StatusForbidden {
			t.Errorf("%s tạo chi nhánh: %d %s, muốn 403", name, status, raw)
		}
	}
	// Đọc: chủ/admin/giáo vụ/vai chỉ-xem được; kế toán, giảng viên, người ngoài, tổ chức khác không.
	for name, tok := range map[string]string{"ORG_OWNER": e.owner, "ORG_ACADEMIC": e.academic, "viewer": e.viewer} {
		if status, raw := e.req(tok, "GET", basePath, nil); status != fiber.StatusOK || !strings.Contains(raw, "CS ORG_OWNER") {
			t.Errorf("%s đọc chi nhánh: %d %s, muốn 200", name, status, raw)
		}
	}
	for _, name := range []string{"ORG_ACCOUNTANT", "ORG_TEACHER", "người ngoài", "chủ tổ chức B"} {
		if status, raw := e.req(denied[name], "GET", basePath, nil); status != fiber.StatusForbidden {
			t.Errorf("%s đọc chi nhánh: %d %s, muốn 403", name, status, raw)
		}
	}

	// Chi nhánh/phòng: tên trùng (không phân biệt hoa thường) 409, id của tổ chức khác 404.
	_, raw := e.req(e.owner, "POST", basePath, map[string]any{"name": "Cơ sở 1", "address": "1 Lê Lợi"})
	branch := idOf(t, raw)
	if status, raw := e.req(e.owner, "POST", basePath, map[string]any{"name": "cơ SỞ 1"}); status != fiber.StatusConflict || !strings.Contains(raw, "BRANCH_NAME_TAKEN") {
		t.Errorf("trùng tên chi nhánh: %d %s, muốn 409 BRANCH_NAME_TAKEN", status, raw)
	}
	if status, raw := e.req(e.ownerB, "PUT", "/api/organizations/"+e.orgB.ID.String()+"/branches/"+branch, map[string]any{"name": "chiếm"}); status != fiber.StatusNotFound {
		t.Errorf("sửa chi nhánh của tổ chức khác qua URL tổ chức mình: %d %s, muốn 404", status, raw)
	}
	roomPath := basePath + "/" + branch + "/rooms"
	status, raw := e.req(e.academic, "POST", roomPath, map[string]any{"name": "P101", "capacity": 30})
	if status != fiber.StatusCreated {
		t.Fatalf("giáo vụ tạo phòng: %d %s", status, raw)
	}
	room := idOf(t, raw)
	if status, raw := e.req(e.academic, "POST", roomPath, map[string]any{"name": "p101"}); status != fiber.StatusConflict || !strings.Contains(raw, "ROOM_NAME_TAKEN") {
		t.Errorf("trùng tên phòng: %d %s, muốn 409 ROOM_NAME_TAKEN", status, raw)
	}
	if status, raw := e.req(e.academic, "POST", roomPath, map[string]any{"name": "P102", "capacity": -5}); status != fiber.StatusBadRequest {
		t.Errorf("sức chứa âm: %d %s, muốn 400", status, raw)
	}
	if status, raw := e.req(e.viewer, "PUT", base+"/rooms/"+room, map[string]any{"name": "x"}); status != fiber.StatusForbidden {
		t.Errorf("vai chỉ-xem sửa phòng: %d %s, muốn 403", status, raw)
	}
	if status, raw := e.req(e.academic, "PUT", base+"/rooms/"+room, map[string]any{"capacity": 40}); status != fiber.StatusOK || !strings.Contains(raw, `"capacity":40`) {
		t.Errorf("sửa phòng: %d %s", status, raw)
	}
	// Xoá chi nhánh còn phòng: 409; xoá phòng rồi xoá chi nhánh: 200.
	if status, raw := e.req(e.owner, "DELETE", basePath+"/"+branch, nil); status != fiber.StatusConflict || !strings.Contains(raw, "BRANCH_HAS_ROOMS") {
		t.Errorf("xoá chi nhánh còn phòng: %d %s, muốn 409 BRANCH_HAS_ROOMS", status, raw)
	}
	if status, raw := e.req(e.owner, "DELETE", base+"/rooms/"+room, nil); status != fiber.StatusOK {
		t.Errorf("xoá phòng: %d %s", status, raw)
	}
	if status, raw := e.req(e.owner, "DELETE", basePath+"/"+branch, nil); status != fiber.StatusOK {
		t.Errorf("xoá chi nhánh: %d %s", status, raw)
	}
	// Tổ chức không còn hoạt động: không cấp quyền.
	e.must(e.db.Model(&model.Organization{}).Where("id = ?", e.orgA.ID).Update("status", "inactive").Error)
	if status, raw := e.req(e.owner, "GET", basePath, nil); status != fiber.StatusForbidden {
		t.Errorf("tổ chức inactive: %d %s, muốn 403", status, raw)
	}
}
