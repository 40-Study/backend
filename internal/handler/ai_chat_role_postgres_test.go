package handler

// Vai trò gửi sang AI harness là danh sách đóng. Tên vai trong JWT (active_role) có thể là tên do tổ chức tự đặt,
// nên một vai tổ chức tên "ADMIN" không bao giờ được thành actor ADMIN. Quyền đọc từ Postgres thật.

import (
	"io"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/database"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/testutil/pgtest"
)

func TestAIChatRole_ClosedWhitelist_Postgres(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mkUser := func(name string) model.User {
		s := uuid.NewString()
		u := model.User{Email: "ai-role-" + name + "-" + s + "@40study.test", PasswordHash: "x", UserName: "ai-role-" + name + "-" + s[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		return u
	}
	// Quản trị viên thật: vai hệ thống có quyền "*". Người còn lại không có vai hệ thống nào.
	admin, plain := mkUser("admin"), mkUser("plain")
	wildcard := model.Permission{Name: "*", Status: "active"}
	if err := db.Where("name = ?", "*").FirstOrCreate(&wildcard).Error; err != nil {
		t.Fatal(err)
	}
	role := model.SystemRole{Name: "SYSTEM_ADMIN", Status: "active"}
	if err := db.Where("name = ?", "SYSTEM_ADMIN").FirstOrCreate(&role).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("system_role_id = ? AND permission_id = ?", role.ID, wildcard.ID).
		FirstOrCreate(&model.SystemRolePermission{SystemRoleID: role.ID, PermissionID: wildcard.ID}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.UserSystemRole{UserID: admin.ID, SystemRoleID: role.ID, Status: model.UserSystemRoleStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	checker := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db),
		repository.NewUserOrganizationRoleRepository(db), repository.NewRoleRepository(db))
	h := NewAIHandler(nil, checker)

	app := fiber.New()
	app.Get("/role", func(c *fiber.Ctx) error {
		userID := uuid.MustParse(c.Query("user"))
		if c.Query("has_role") == "1" {
			c.Locals("active_role", c.Query("role"))
		}
		return c.SendString(h.chatRole(c, userID))
	})
	got := func(user model.User, activeRole string, hasRole bool) string {
		t.Helper()
		q := url.Values{"user": {user.ID.String()}, "role": {activeRole}}
		if hasRole {
			q.Set("has_role", "1")
		}
		req := httptest.NewRequest("GET", "/role?"+q.Encode(), nil)
		res, err := app.Test(req, 20000)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(res.Body)
		return string(raw)
	}

	cases := []struct {
		name, activeRole, want string
		user                   model.User
	}{
		{"học viên", "STUDENT", "STUDENT", plain},
		{"giảng viên", "TEACHER", "TEACHER", plain},
		{"phụ huynh", "PARENT", "PARENT", plain},
		{"quản trị viên còn quyền trong DB", "SYSTEM_ADMIN", "ADMIN", admin},
		{"SYSTEM_ADMIN trong JWT nhưng không có quyền trong DB", "SYSTEM_ADMIN", "STUDENT", plain},
		{"vai tổ chức tự đặt tên ADMIN", "ADMIN", "STUDENT", plain},
		{"vai tổ chức ADMIN của chính quản trị viên", "ADMIN", "STUDENT", admin},
		{"vai tổ chức tên admin chữ thường", "admin", "STUDENT", plain},
		{"vai tổ chức tên có khoảng trắng", " Admin ", "STUDENT", plain},
		{"vai tổ chức tên SYSTEM", "SYSTEM", "STUDENT", plain},
		{"chủ tổ chức", "ORG_OWNER", "STUDENT", plain},
		{"tên vai hệ thống viết thường", "teacher", "STUDENT", plain},
	}
	for _, tc := range cases {
		if role := got(tc.user, tc.activeRole, true); role != tc.want {
			t.Errorf("%s (active_role=%q): muốn %s, nhận %s", tc.name, tc.activeRole, tc.want, role)
		}
	}
	if role := got(plain, "", false); role != "STUDENT" {
		t.Errorf("JWT không có active_role: muốn STUDENT, nhận %s", role)
	}
}
