package router

// Route thật (AuthMiddleware -> PermissionChecker -> handler -> service, Postgres thật) cho khoá học của tổ chức:
//   - GET /organizations/:organization_id/courses chỉ cho ORG_COURSES_VIEW/MANAGE hoặc COURSES_APPROVE_OWN_ORG của ĐÚNG tổ chức
//     trên URL, và chỉ trả khoá của tổ chức đó (organization_id trong query không ghi đè được);
//   - PUT /courses/:id: chủ / quản trị / giáo vụ của tổ chức sở hữu sửa được khoá của tổ chức; kế toán, giảng viên khác, người ngoài,
//     chủ tổ chức khác thì không; khoá cá nhân không bị nâng quyền;
//   - POST /courses với organization_id: giáo vụ (không COURSES_CREATE) tạo được trong tổ chức mình, kế toán thì 403.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type orgCourseRouteEnv struct {
	*gd0RouteEnv
	orgB                                                             model.Organization
	owner, orgAdmin, academic, accountant, teacher, ownerB, stranger model.User
	tok                                                              map[string]string
}

func newOrgCourseRouteEnv(t *testing.T) *orgCourseRouteEnv {
	t.Helper()
	e := &orgCourseRouteEnv{gd0RouteEnv: newGD0RouteEnv(t), tok: map[string]string{}}
	e.orgB = model.Organization{Name: "GD0 route B " + uuid.NewString()[:6]}
	e.must(e.db.Create(&e.orgB).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), e.db); err != nil {
		t.Fatal(err)
	}
	a, b := e.orgA, e.orgB
	e.owner, e.orgAdmin, e.academic, e.accountant = e.user("owner"), e.user("orgadmin"), e.user("academic"), e.user("accountant")
	e.teacher, e.ownerB, e.stranger = e.user("teacher"), e.user("ownerb"), e.user("stranger")
	e.grant(e.owner, a, e.role(a, repository.OrgOwnerRoleName))
	e.grant(e.orgAdmin, a, e.role(a, repository.OrgAdminRoleName))
	e.grant(e.academic, a, e.role(a, repository.OrgAcademicRoleName))
	e.grant(e.accountant, a, e.role(a, repository.OrgAccountantRoleName))
	e.grant(e.teacher, a, e.role(a, repository.OrgTeacherRoleName))
	e.grant(e.ownerB, b, e.role(b, repository.OrgOwnerRoleName))
	e.tok["owner"] = e.token(e.owner, repository.OrgOwnerRoleName, &a.ID)
	e.tok["admin"] = e.token(e.orgAdmin, repository.OrgAdminRoleName, &a.ID)
	e.tok["academic"] = e.token(e.academic, repository.OrgAcademicRoleName, &a.ID)
	e.tok["accountant"] = e.token(e.accountant, repository.OrgAccountantRoleName, &a.ID)
	e.tok["teacher"] = e.token(e.teacher, repository.OrgTeacherRoleName, &a.ID)
	e.tok["ownerB"] = e.token(e.ownerB, repository.OrgOwnerRoleName, &b.ID)
	e.tok["stranger"] = e.token(e.stranger, "STUDENT", nil)

	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db),
		uorRepo, repository.NewRoleRepository(e.db))
	svc := service.NewCourseService(repository.NewCourseRepository(e.db), repository.NewCategoryRepository(e.db),
		repository.NewTagRepository(e.db), repository.NewEnrollmentRepository(e.db)).
		WithOrgAccess(repository.NewClassRepository(e.db), pc, repository.NewTeacherRepository(e.db))
	courseH := handler.NewCourseHandler(svc, pc)
	api := e.app.Group("/api")
	SetupCourseRoutes(api, e.cfg, courseH, nil, nil, nil, nil, nil, nil, nil, e.rdb, nil)
	SetupOrgCourseRoutes(api, e.cfg, courseH, e.rdb, pc)
	return e
}

func (e *orgCourseRouteEnv) course(author model.User, org *model.Organization, status string) model.Course {
	e.t.Helper()
	s := uuid.NewString()[:8]
	c := model.Course{InstructorID: author.ID, Title: "Route " + s, Slug: "route-" + s, Price: decimal.Zero, Status: status}
	if org != nil {
		c.OrganizationID = &org.ID
	}
	e.must(e.db.Create(&c).Error)
	return c
}

func listedCourseIDs(t *testing.T, raw string) map[string]bool {
	t.Helper()
	var body struct {
		Data struct {
			Courses []struct {
				ID string `json:"id"`
			} `json:"courses"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatalf("giải mã danh sách: %v (%s)", err, raw)
	}
	out := map[string]bool{}
	for _, c := range body.Data.Courses {
		out[c.ID] = true
	}
	return out
}

func TestOrgCourseRoute_DanhSachTheoQuyenVaTheoToChuc(t *testing.T) {
	e := newOrgCourseRouteEnv(t)
	a1 := e.course(e.teacher, &e.orgA, model.CourseStatusDraft)
	a2 := e.course(e.teacher, &e.orgA, model.CourseStatusPublished)
	b1 := e.course(e.ownerB, &e.orgB, model.CourseStatusDraft)
	personal := e.course(e.teacher, nil, model.CourseStatusDraft)
	path := "/api/organizations/" + e.orgA.ID.String() + "/courses"

	for _, who := range []string{"owner", "admin", "academic"} {
		status, raw := e.do(e.tok[who], "GET", path+"?organization_id="+e.orgB.ID.String(), "")
		if status != fiber.StatusOK {
			t.Fatalf("%s xem danh sách khoá của tổ chức: %d %s", who, status, raw)
		}
		ids := listedCourseIDs(t, raw)
		if !ids[a1.ID.String()] || !ids[a2.ID.String()] || ids[b1.ID.String()] || ids[personal.ID.String()] || len(ids) != 2 {
			t.Fatalf("%s: phải chỉ thấy 2 khoá của tổ chức A (kể cả nháp), organization_id trong query không ghi đè: %v", who, ids)
		}
	}
	if status, raw := e.do(e.tok["owner"], "GET", path+"?status=draft", ""); status != fiber.StatusOK || len(listedCourseIDs(t, raw)) != 1 {
		t.Fatalf("lọc status=draft: %d %s", status, raw)
	}
	if status, _ := e.do(e.tok["owner"], "GET", path+"?status=bogus", ""); status != fiber.StatusBadRequest {
		t.Fatalf("status lạ muốn 400, được %d", status)
	}
	for _, who := range []string{"accountant", "teacher", "ownerB", "stranger"} {
		if status, raw := e.do(e.tok[who], "GET", path, ""); status != fiber.StatusForbidden {
			t.Errorf("%s xem danh sách khoá tổ chức A: %d %s, muốn 403", who, status, raw)
		}
	}
	if status, _ := e.do("", "GET", path, ""); status != fiber.StatusUnauthorized {
		t.Errorf("không đăng nhập muốn 401, được %d", status)
	}
}

func TestOrgCourseRoute_SuaKhoaCuaToChuc(t *testing.T) {
	e := newOrgCourseRouteEnv(t)
	orgCourse := e.course(e.teacher, &e.orgA, model.CourseStatusDraft)
	personal := e.course(e.teacher, nil, model.CourseStatusDraft)
	body := `{"title":"Tên mới từ route"}`
	for who, want := range map[string]int{
		"owner": fiber.StatusOK, "admin": fiber.StatusOK, "academic": fiber.StatusOK,
		"accountant": fiber.StatusForbidden, "ownerB": fiber.StatusForbidden, "stranger": fiber.StatusForbidden,
	} {
		if status, raw := e.do(e.tok[who], "PUT", "/api/courses/"+orgCourse.ID.String(), body); status != want {
			t.Errorf("%s sửa khoá của tổ chức: %d %s, muốn %d", who, status, raw, want)
		}
	}
	// Khoá cá nhân của giảng viên tổ chức: không ai trong tổ chức được nâng quyền.
	for _, who := range []string{"owner", "admin", "academic"} {
		if status, raw := e.do(e.tok[who], "PUT", "/api/courses/"+personal.ID.String(), body); status != fiber.StatusForbidden {
			t.Errorf("%s sửa khoá cá nhân: %d %s, muốn 403", who, status, raw)
		}
	}
}

func TestOrgCourseRoute_TaoKhoaDuoiDanhNghiaToChuc(t *testing.T) {
	e := newOrgCourseRouteEnv(t)
	payload := func(org uuid.UUID) string {
		return `{"title":"Khoá của tổ chức","price":0,"is_free":true,"organization_id":"` + org.String() + `"}`
	}
	status, raw := e.do(e.tok["academic"], "POST", "/api/courses", payload(e.orgA.ID))
	if status != fiber.StatusCreated {
		t.Fatalf("giáo vụ tạo khoá trong tổ chức mình: %d %s", status, raw)
	}
	var created struct {
		Data struct {
			ID             string `json:"id"`
			OrganizationID string `json:"organization_id"`
			InstructorID   string `json:"instructor_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &created); err != nil || created.Data.OrganizationID != e.orgA.ID.String() || created.Data.InstructorID != e.academic.ID.String() {
		t.Fatalf("khoá phải thuộc tổ chức A, người tạo là tác giả: %s", raw)
	}
	// Không tạo hộ tổ chức khác, dù là chủ của một tổ chức.
	if status, raw = e.do(e.tok["ownerB"], "POST", "/api/courses", payload(e.orgA.ID)); status != fiber.StatusForbidden || routeCode(raw) != "COURSE_ORG_FORBIDDEN" {
		t.Errorf("chủ tổ chức B tạo khoá trong A: %d %s, muốn 403 COURSE_ORG_FORBIDDEN", status, raw)
	}
	if status, raw = e.do(e.tok["accountant"], "POST", "/api/courses", payload(e.orgA.ID)); status != fiber.StatusForbidden || routeCode(raw) != "COURSE_ORG_FORBIDDEN" {
		t.Errorf("kế toán tạo khoá: %d %s, muốn 403 COURSE_ORG_FORBIDDEN", status, raw)
	}
	// Không gửi organization_id: luật cũ (cần COURSES_CREATE), giáo vụ không có.
	if status, raw = e.do(e.tok["academic"], "POST", "/api/courses", `{"title":"Khoá cá nhân","price":0,"is_free":true}`); status != fiber.StatusForbidden {
		t.Errorf("giáo vụ tạo khoá cá nhân: %d %s, muốn 403 thiếu COURSES_CREATE", status, raw)
	}
}

func routeCode(raw string) string { return gd0Code(raw) }
