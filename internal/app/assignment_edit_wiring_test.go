package app

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

// Wired, not just present: registerAssignmentManageRoutes phải gắn quyền sửa bài (AuthorizeEdit) vào AssignmentHandler —
// chủ tổ chức của lớp sửa được bài qua PUT /assignments/:id, và DELETE bài đã có bài nộp vẫn bị chặn 409. Handler chưa qua
// đăng ký thì chủ tổ chức (không CanManage) bị từ chối: đối chứng cho thấy test bắt được việc quên nối.
func TestRegisterAssignmentManageRoutes_WiresEditAuthorizer(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	repos := InitRepositories(db)
	res := &Resources{DB: db, Config: &config.Config{}}
	permChecker := middleware.NewPermissionChecker(repos.UserSystemRole, repos.SystemRole, repos.UserOrganizationRole, repos.Role)
	svcs := InitServices(res, repos, socket.NewNotifier(socket.NewHub()), permChecker)

	mk := func(v any) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	user := func(name string) model.User {
		u := model.User{Email: "wire-edit-" + name + "-" + uuid.NewString()[:8] + "@wire.test", UserName: "wire-edit-" + name + "-" + uuid.NewString()[:6], PasswordHash: "x"}
		mk(&u)
		return u
	}
	owner, student := user("owner"), user("student")
	org := model.Organization{Name: "Wire org " + uuid.NewString()[:8], Status: "active"}
	mk(&org)
	role := model.Role{Name: "ORG_OWNER", OrganizationID: &org.ID, Status: model.RoleStatusActive, Description: sql.NullString{String: "chủ", Valid: true}}
	mk(&role)
	// Từ GD0 B0b quyền sửa bài của tổ chức theo ORG_ASSIGNMENTS_MANAGE (không theo tên vai): cấp cho vai chủ như backfill.
	for _, name := range []string{"ORG_ASSIGNMENTS_MANAGE", "ORG_CLASSES_VIEW"} {
		var perm model.Permission
		if err := db.Where(model.Permission{Name: name}).Attrs(model.Permission{Status: "active"}).FirstOrCreate(&perm).Error; err != nil {
			t.Fatal(err)
		}
		mk(&model.RolePermission{RoleID: role.ID, PermissionID: perm.ID})
	}
	mk(&model.UserOrganizationRole{UserID: owner.ID, RoleID: role.ID, OrganizationID: org.ID, Status: model.UserOrgRoleStatusActive})
	class := model.Class{Name: "Lớp wire edit", Status: "active", OrganizationID: &org.ID}
	mk(&class)
	a := model.Assignment{ClassID: &class.ID, Type: "homework", Title: "Bài wire", Description: "d", Language: []string{"text"}, TimeLimit: 2, MemoryLimit: 128}
	mk(&a)
	mk(&model.Submission{AssignmentID: a.ID, UserID: student.ID, Language: "text", Code: "bài làm", Verdict: model.VerdictPending})

	asOwner := func(h *handler.AssignmentHandler) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error { c.Locals("user_id", owner.ID); return c.Next() })
		app.Put("/assignments/:id", h.Update)
		app.Delete("/assignments/:id", h.Delete)
		return app
	}
	do := func(app *fiber.App, method, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, "/assignments/"+a.ID.String(), strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		out := map[string]any{}
		_ = json.Unmarshal(raw, &out)
		return resp.StatusCode, out
	}

	// Đối chứng: chưa nối -> chỉ còn luật CanManage cũ -> chủ tổ chức bị từ chối.
	if status, body := do(asOwner(handler.NewAssignmentHandler(svcs.Assignment, nil, permChecker)), "PUT", `{"title":"Không nối"}`); status != fiber.StatusForbidden && status != fiber.StatusNotFound {
		t.Fatalf("handler chưa nối: status=%d body=%v, muốn bị từ chối (403/404)", status, body)
	}

	wired := handler.NewAssignmentHandler(svcs.Assignment, nil, permChecker)
	registerAssignmentManageRoutes(fiber.New(), res, svcs, permChecker, wired)
	app := asOwner(wired)
	if status, body := do(app, "PUT", `{"title":"Chủ tổ chức sửa"}`); status != fiber.StatusOK {
		t.Fatalf("chủ tổ chức PUT bài: status=%d body=%v (chưa nối AuthorizeEdit?)", status, body)
	}
	var got model.Assignment
	if err := db.First(&got, "id = ?", a.ID).Error; err != nil || got.Title != "Chủ tổ chức sửa" {
		t.Fatalf("tiêu đề sau PUT: %q err=%v", got.Title, err)
	}
	if status, body := do(app, "DELETE", ""); status != fiber.StatusConflict || body["code"] != "ERR_ASSIGNMENT_HAS_SUBMISSIONS" {
		t.Fatalf("chủ tổ chức xoá bài đã có bài nộp: status=%d body=%v, muốn 409 ERR_ASSIGNMENT_HAS_SUBMISSIONS", status, body)
	}
}
