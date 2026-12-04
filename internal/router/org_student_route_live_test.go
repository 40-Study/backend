package router

// ORG-2.x (Postgres + route thật): học viên của tổ chức đi qua AuthMiddleware -> RequireOrgAnyPermission THẬT -> handler ->
// service -> Postgres (schema tạm). Chủ / quản trị / giáo vụ của tổ chức A đọc được; kế toán, giảng viên, học viên, người ngoài,
// chủ tổ chức B và chính chủ A khi đang chọn tổ chức khác đều 403; không token 401.

import (
	"net/http/httptest"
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

type orgStudentRouteEnv struct {
	*gd0RouteEnv
	orgB    model.Organization
	toks    map[string]string
	student model.User
	classA  model.Class
	classB  model.Class
}

func newOrgStudentRouteEnv(t *testing.T) *orgStudentRouteEnv {
	t.Helper()
	g := newGD0RouteEnv(t)
	e := &orgStudentRouteEnv{gd0RouteEnv: g, toks: map[string]string{}}
	e.orgB = model.Organization{Name: "Student route B " + uuid.NewString()[:6]}
	e.must(e.db.Create(&e.orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(t.Context(), e.db); err != nil {
		t.Fatal(err)
	}
	for key, role := range map[string]string{"owner": repository.OrgOwnerRoleName, "admin": repository.OrgAdminRoleName,
		"academic": repository.OrgAcademicRoleName, "accountant": repository.OrgAccountantRoleName,
		"org-teacher": repository.OrgTeacherRoleName, "org-student": repository.OrgStudentRoleName} {
		u := e.user(key)
		e.grant(u, e.orgA, e.role(e.orgA, role))
		e.toks[key] = e.token(u, role, &e.orgA.ID)
	}
	ownerB := e.user("owner-b")
	e.grant(ownerB, e.orgB, e.role(e.orgB, repository.OrgOwnerRoleName))
	e.toks["owner-b"] = e.token(ownerB, repository.OrgOwnerRoleName, &e.orgB.ID)
	// Chủ tổ chức A nhưng token đang chọn tổ chức B (không "đứng vai" đúng tổ chức A).
	ownerA := e.user("owner-a-other-active")
	e.grant(ownerA, e.orgA, e.role(e.orgA, repository.OrgOwnerRoleName))
	e.toks["owner-a-wrong-active"] = e.token(ownerA, repository.OrgOwnerRoleName, &e.orgB.ID)
	e.toks["outsider"] = e.token(e.user("outsider"), "STUDENT", nil)

	e.classA = model.Class{Name: "Lớp A", Status: "active", OrganizationID: &e.orgA.ID}
	e.classB = model.Class{Name: "Lớp B", Status: "active", OrganizationID: &e.orgB.ID}
	e.must(e.db.Create(&e.classA).Error)
	e.must(e.db.Create(&e.classB).Error)
	e.student = e.user("stu")
	e.must(e.db.Create(&model.StudentClass{StudentID: e.student.ID, ClassID: e.classA.ID, Status: "active"}).Error)

	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db), uorRepo, repository.NewRoleRepository(e.db))
	insight := service.NewStudentInsightService(e.db, repository.NewClassRepository(e.db), repository.NewCourseRepository(e.db), pc, nil)
	SetupOrgStudentRoutes(e.app.Group("/api"), e.cfg, handler.NewOrgStudentHandler(service.NewOrgStudentService(insight)), handler.NewStudentInsightHandler(insight), e.rdb, pc)
	return e
}

func TestOrgStudentRoutes_Directory(t *testing.T) {
	e := newOrgStudentRouteEnv(t)
	path := "/api/organizations/" + e.orgA.ID.String() + "/students"

	for _, who := range []string{"owner", "admin", "academic"} {
		status, raw := e.do(e.toks[who], "GET", path, "")
		if status != fiber.StatusOK || !strings.Contains(raw, e.student.ID.String()) {
			t.Errorf("%s đọc danh bạ: %d %s, muốn 200 có học viên", who, status, raw)
		}
		if status, raw := e.do(e.toks[who], "GET", path+"/classes", ""); status != fiber.StatusOK || !strings.Contains(raw, "Lớp A") || strings.Contains(raw, "Lớp B") {
			t.Errorf("%s đọc lớp: %d %s, muốn 200 chỉ lớp A", who, status, raw)
		}
		if status, raw := e.do(e.toks[who], "GET", path+"?class_id="+e.classB.ID.String(), ""); status != fiber.StatusNotFound {
			t.Errorf("%s lọc theo lớp tổ chức B: %d %s, muốn 404", who, status, raw)
		}
		if status, _ := e.do(e.toks[who], "GET", path+"?sort=email", ""); status != fiber.StatusBadRequest {
			t.Errorf("%s sort sai: %d, muốn 400", who, status)
		}
	}
	for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b", "owner-a-wrong-active"} {
		if status, raw := e.do(e.toks[who], "GET", path, ""); status != fiber.StatusForbidden {
			t.Errorf("%s đọc danh bạ A: %d %s, muốn 403", who, status, raw)
		}
	}
	// Chủ A không đọc được tổ chức B.
	if status, _ := e.do(e.toks["owner"], "GET", "/api/organizations/"+e.orgB.ID.String()+"/students", ""); status != fiber.StatusForbidden {
		t.Errorf("chủ A đọc tổ chức B: %d, muốn 403", status)
	}
	// Không token.
	resp, err := e.app.Test(httptest.NewRequest("GET", path, nil), -1)
	if err != nil || resp.StatusCode != fiber.StatusUnauthorized {
		t.Errorf("không token: %v %v, muốn 401", resp, err)
	}
	if status, _ := e.do(e.toks["owner"], "GET", "/api/organizations/not-a-uuid/students", ""); status != fiber.StatusBadRequest {
		t.Errorf("id tổ chức sai: %d, muốn 400", status)
	}
}

func TestOrgStudentRoutes_Profile(t *testing.T) {
	e := newOrgStudentRouteEnv(t)
	base := "/api/organizations/" + e.orgA.ID.String()
	profile := base + "/students/" + e.student.ID.String()

	for _, who := range []string{"owner", "admin", "academic"} {
		if status, raw := e.do(e.toks[who], "GET", profile, ""); status != fiber.StatusOK || !strings.Contains(raw, "\"fees_visible\"") || strings.Contains(raw, "\"streak\"") {
			t.Errorf("%s đọc hồ sơ: %d %s, muốn 200 có fees_visible và không có streak", who, status, raw)
		}
		for _, tab := range []string{"assignments", "attendance", "grades", "progress", "ai-evaluations"} {
			if status, raw := e.do(e.toks[who], "GET", base+"/student-insights/"+e.student.ID.String()+"/"+tab, ""); status != fiber.StatusOK {
				t.Errorf("%s đọc tab %s: %d %s, muốn 200", who, tab, status, raw)
			}
		}
		// Lớp của tổ chức B qua tab: 404, không dò được.
		if status, _ := e.do(e.toks[who], "GET", base+"/student-insights/"+e.student.ID.String()+"/grades?class_id="+e.classB.ID.String(), ""); status != fiber.StatusNotFound {
			t.Errorf("%s tab với lớp tổ chức B: %d, muốn 404", who, status)
		}
	}
	for _, who := range []string{"accountant", "org-teacher", "org-student", "outsider", "owner-b", "owner-a-wrong-active"} {
		if status, _ := e.do(e.toks[who], "GET", profile, ""); status != fiber.StatusForbidden {
			t.Errorf("%s đọc hồ sơ: %d, muốn 403", who, status)
		}
		if status, _ := e.do(e.toks[who], "GET", base+"/student-insights/"+e.student.ID.String()+"/grades", ""); status != fiber.StatusForbidden {
			t.Errorf("%s đọc tab điểm: %d, muốn 403", who, status)
		}
	}
	// Học viên ngoài tổ chức A: 404; id sai: 400.
	other := e.user("not-in-a")
	if status, _ := e.do(e.toks["owner"], "GET", base+"/students/"+other.ID.String(), ""); status != fiber.StatusNotFound {
		t.Errorf("học viên ngoài tổ chức: %d, muốn 404", status)
	}
	if status, _ := e.do(e.toks["owner"], "GET", base+"/students/xyz", ""); status != fiber.StatusBadRequest {
		t.Errorf("id học viên sai: %d, muốn 400", status)
	}
	// /students/classes vẫn là route danh sách lớp, không bị :studentId nuốt.
	if status, raw := e.do(e.toks["owner"], "GET", base+"/students/classes", ""); status != fiber.StatusOK || !strings.Contains(raw, "Lớp A") {
		t.Errorf("/students/classes: %d %s", status, raw)
	}
}
