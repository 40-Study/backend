package middleware

import (
	"context"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/utils"
)

type fakeLockChecker struct{ locked map[string]bool }

func (f fakeLockChecker) OwnerLocked(_ context.Context, ownerType string, id uuid.UUID) (bool, *time.Time) {
	if f.locked[ownerType+":"+id.String()] {
		t := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		return true, &t
	}
	return false, nil
}

func TestPlatformFeeLockMiddleware(t *testing.T) {
	cfg := &config.Config{JWTSecret: "test-secret-platform-fee", JWTAccessExpiration: time.Hour, JWTRefreshExpiration: time.Hour}
	teacher, orgOwner, student := uuid.New(), uuid.New(), uuid.New()
	org, other := uuid.New(), uuid.New()
	checker := fakeLockChecker{locked: map[string]bool{"TEACHER:" + teacher.String(): true, "ORG:" + org.String(): true}}

	app := fiber.New()
	app.Use(PlatformFeeLock(cfg, checker))
	app.All("/*", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	token := func(user uuid.UUID, role string, orgID *uuid.UUID) string {
		access, _, err := utils.GenerateTokens(cfg, user, uuid.New(), role, orgID, 1)
		if err != nil {
			t.Fatalf("tạo token: %v", err)
		}
		return access
	}
	cases := []struct {
		name, method, path, tok string
		want                    int
	}{
		{"giảng viên hết hạn gọi API giảng dạy", "GET", "/api/courses/mine", token(teacher, "TEACHER", nil), 403},
		{"giảng viên hết hạn vẫn vào nhóm phí sàn", "POST", "/api/platform-fee/invoices", token(teacher, "TEACHER", nil), 200},
		{"giảng viên hết hạn vẫn đăng nhập/đổi vai", "POST", "/api/auth/switch-role", token(teacher, "TEACHER", nil), 200},
		{"giảng viên hết hạn vẫn đọc thông báo", "GET", "/api/notifications", token(teacher, "TEACHER", nil), 200},
		{"giảng viên hết hạn vẫn đổi tổ chức", "GET", "/api/me/organizations", token(teacher, "TEACHER", nil), 200},
		{"chủ trung tâm của tổ chức hết hạn: ghi bị chặn", "POST", "/api/organizations/x/classes", token(orgOwner, "ORG_OWNER", &org), 403},
		{"chủ trung tâm của tổ chức hết hạn: đọc được (04/12)", "GET", "/api/organizations/x/classes", token(orgOwner, "ORG_OWNER", &org), 200},
		{"chủ trung tâm của tổ chức hết hạn: HEAD đọc được", "HEAD", "/api/organizations/x/classes", token(orgOwner, "ORG_OWNER", &org), 200},
		{"chủ trung tâm của tổ chức hết hạn: PUT/PATCH/DELETE bị chặn", "PATCH", "/api/organizations/x", token(orgOwner, "ORG_OWNER", &org), 403},
		{"chủ trung tâm của tổ chức hết hạn: DELETE bị chặn", "DELETE", "/api/classes/x", token(orgOwner, "ORG_OWNER", &org), 403},
		{"chủ trung tâm của tổ chức hết hạn vẫn đóng phí", "POST", "/api/platform-fee/invoices", token(orgOwner, "ORG_OWNER", &org), 200},
		{"giảng viên tổ chức hết hạn: đọc được", "GET", "/api/classes", token(uuid.New(), "ORG_TEACHER", &org), 200},
		{"giảng viên tổ chức hết hạn: ghi bị chặn", "PUT", "/api/classes/x", token(uuid.New(), "ORG_TEACHER", &org), 403},
		{"quản trị tổ chức hết hạn: đọc được", "GET", "/api/classes", token(uuid.New(), "ORG_ADMIN", &org), 200},
		{"giáo vụ tổ chức hết hạn: đọc được", "GET", "/api/classes", token(uuid.New(), "ORG_ACADEMIC", &org), 200},
		{"kế toán tổ chức hết hạn: đọc được", "GET", "/api/classes", token(uuid.New(), "ORG_ACCOUNTANT", &org), 200},
		{"kế toán tổ chức hết hạn vẫn kiểm tra thanh toán", "POST", "/api/platform-fee/invoices/x/verify", token(uuid.New(), "ORG_ACCOUNTANT", &org), 200},
		{"giảng viên cá nhân hết hạn: HEAD cũng bị chặn (luật 02/12)", "HEAD", "/api/courses/mine", token(teacher, "TEACHER", nil), 403},
		{"giảng viên hết hạn đang chọn tổ chức còn hạn: vẫn khoá toàn bộ", "GET", "/api/classes", token(teacher, "TEACHER", &other), 403},
		{"quản trị tổ chức hết hạn (GD0)", "POST", "/api/classes", token(uuid.New(), "ORG_ADMIN", &org), 403},
		{"giáo vụ tổ chức hết hạn (GD0)", "POST", "/api/classes", token(uuid.New(), "ORG_ACADEMIC", &org), 403},
		{"kế toán tổ chức hết hạn (GD0)", "POST", "/api/classes", token(uuid.New(), "ORG_ACCOUNTANT", &org), 403},
		{"học viên tổ chức không bị chặn ở tầng API", "GET", "/api/classes", token(student, "ORG_STUDENT", &org), 200},
		{"học viên thường không bị chặn", "GET", "/api/courses", token(student, "STUDENT", nil), 200},
		{"giảng viên còn hạn", "GET", "/api/courses/mine", token(uuid.New(), "TEACHER", nil), 200},
		{"không token: để route tự trả 401", "GET", "/api/courses/mine", "", 200},
		{"token rác: để route tự trả 401", "GET", "/api/courses/mine", "garbage", 200},
		{"preflight CORS", "OPTIONS", "/api/courses/mine", token(teacher, "TEACHER", nil), 200},
		{"đường không thuộc /api", "GET", "/swagger/index.html", token(teacher, "TEACHER", nil), 200},
		{"giảng viên hết hạn ở vai học viên vẫn học được (quản lý bị chặn ở service)", "GET", "/api/courses/mine", token(teacher, "STUDENT", nil), 200},
		{"nhóm admin phí sàn luôn mở", "POST", "/api/admin/platform-fee/subscriptions", token(teacher, "TEACHER", nil), 200},
		{"đường viết hoa không né allow-list", "GET", "/API/Courses/mine", token(teacher, "TEACHER", nil), 403},
		{"nhóm phí sàn viết hoa vẫn được", "GET", "/API/Platform-Fee/me", token(teacher, "TEACHER", nil), 200},
		{"tiền tố giả không lọt allow-list", "GET", "/api/platform-feeX/hack", token(teacher, "TEACHER", nil), 403},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, nil)
		if c.tok != "" {
			req.Header.Set("Authorization", "Bearer "+c.tok)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if resp.StatusCode != c.want {
			t.Errorf("%s: status %d muốn %d", c.name, resp.StatusCode, c.want)
		}
	}
}

func TestPlatformFeeAllowedPathRejectsLookalikes(t *testing.T) {
	for path, want := range map[string]bool{
		"/api/platform-fee":         true,
		"/api/platform-fee/me":      true,
		"/api/platform-feeX":        false,
		"/api/auth/login":           true,
		"/api/authors":              false,
		"/api/notifications/unread": true,
		"/api/notificationsX":       false,
		"/api/courses":              false,
		"/health":                   true,
	} {
		if got := PlatformFeeAllowedPath(path); got != want {
			t.Errorf("%s: %v muốn %v", path, got, want)
		}
	}
}

// Allow-list là tập đóng: mỗi tiền tố mở quyền ghi cho đối tác đang nợ phí. Thêm/bớt tiền tố phải sửa bảng này (và
// platformFeeAllowedWriteRoutes ở router/platform_fee_lock_inventory_test.go) có chủ đích.
func TestPlatformFeeAllowedPrefixesSnapshot(t *testing.T) {
	want := []string{
		"/api/platform-fee",
		"/api/admin/platform-fee",
		"/api/auth/",
		"/api/me/organizations",
		"/api/me/org-roles",
		"/api/me/system-roles",
		"/api/notifications",
		"/api/ws",
		"/api/health",
	}
	got := append([]string(nil), platformFeeAllowedPrefixes...)
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("allow-list khoá phí sàn đổi:\n có  %q\n muốn %q\ncập nhật snapshot nếu cố ý", got, want)
	}
}

// Vai được miễn khoá tổ chức cũng là tập đóng (thêm vai vào đây = vai đó ghi được khi tổ chức nợ phí).
func TestPlatformFeeExemptOrgRolesSnapshot(t *testing.T) {
	want := map[string]bool{"ORG_STUDENT": true, "STUDENT": true, "PARENT": true, "SYSTEM_ADMIN": true, "TEACHER_APPLICANT": true}
	if len(want) != len(platformFeeExemptOrgRoles) {
		t.Fatalf("vai miễn khoá đổi: %v", platformFeeExemptOrgRoles)
	}
	for r := range want {
		if !platformFeeExemptOrgRoles[r] {
			t.Fatalf("vai miễn khoá đổi: %v", platformFeeExemptOrgRoles)
		}
	}
}
