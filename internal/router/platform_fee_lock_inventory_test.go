package router

// GD0 B0e: bảng route đầy đủ đi qua middleware.PlatformFeeLock (gắn cấp app, trước mọi route). Dựng toàn bộ route như
// app.go (SetupAllRoutes + các Setup* app.go gọi riêng, bằng reflection để chữ ký đổi không làm vỡ test), lấy
// app.GetRoutes(true), rồi gửi từng (method, path) qua một app chỉ có lớp khoá + stub 200 với checker giả "đang khoá":
//
//   - route ghi (khác GET/HEAD/OPTIONS) ngoài allow-list: ORG_OWNER/ORG_ADMIN/ORG_ACADEMIC/ORG_ACCOUNTANT (và ORG_TEACHER)
//     của tổ chức khoá -> 403 PLATFORM_FEE_EXPIRED; giảng viên (TEACHER) hết hạn -> 403;
//   - GET/HEAD: các vai tổ chức qua lớp khoá (chỉ đọc, chốt 04/12); TEACHER hết hạn vẫn 403 ngoài allow-list (luật 02/12);
//   - ORG_STUDENT/STUDENT/PARENT đang chọn tổ chức khoá không bị lớp khoá chặn (khoá học viên theo nội dung ở service);
//   - route ghi nằm trong allow-list là tập đóng (platformFeeAllowedWriteRoutes): thêm route ghi dưới tiền tố được mở
//     mà không cập nhật bảng thì test đỏ.

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/utils"
)

// platformFeeExtraSetups: các router.Setup* mà internal/app đăng ký NGOÀI SetupAllRoutes. Test
// TestPlatformFeeLockInventory_CoversAppRouterSetups đối chiếu với mã nguồn internal/app.
var platformFeeExtraSetups = map[string]any{
	"SetupAIPlatformToolRoutes":           SetupAIPlatformToolRoutes,
	"SetupAIRoutes":                       SetupAIRoutes,
	"SetupAbsenceRequestRoutes":           SetupAbsenceRequestRoutes,
	"SetupAdminBroadcastRoutes":           SetupAdminBroadcastRoutes,
	"SetupAdminSettingsRoutes":            SetupAdminSettingsRoutes,
	"SetupAssignmentManageRoutes":         SetupAssignmentManageRoutes,
	"SetupAuditLogRoutes":                 SetupAuditLogRoutes,
	"SetupClassStartNowRoutes":            SetupClassStartNowRoutes,
	"SetupCourseIntakeRoutes":             SetupCourseIntakeRoutes,
	"SetupDiscoveryRoutes":                SetupDiscoveryRoutes,
	"SetupFriendRoutes":                   SetupFriendRoutes,
	"SetupLearningSessionRoutes":          SetupLearningSessionRoutes,
	"SetupLessonAttachmentRoutes":         SetupLessonAttachmentRoutes,
	"SetupLiveAssignmentDraftRoutes":      SetupLiveAssignmentDraftRoutes,
	"SetupLiveAttentionTimelineRoutes":    SetupLiveAttentionTimelineRoutes,
	"SetupLiveGameRoutes":                 SetupLiveGameRoutes,
	"SetupLivePollRoutes":                 SetupLivePollRoutes,
	"SetupMCPRoutes":                      SetupMCPRoutes,
	"SetupMessageAttachmentRoutes":        SetupMessageAttachmentRoutes,
	"SetupOpenClassesRoutes":              SetupOpenClassesRoutes,
	"SetupOrgOwnershipRoutes":             SetupOrgOwnershipRoutes,
	"SetupOrgStudentAlertRoutes":          SetupOrgStudentAlertRoutes,
	"SetupOrgStudentRoutes":               SetupOrgStudentRoutes,
	"SetupOrgTimesheetRoutes":             SetupOrgTimesheetRoutes,
	"SetupOrgBranchRoutes":                SetupOrgBranchRoutes,
	"SetupOrgWalletRoutes":                SetupOrgWalletRoutes,
	"SetupOpenDesignRoutes":               SetupOpenDesignRoutes,
	"SetupParentLinkRoutes":               SetupParentLinkRoutes,
	"SetupParentTuitionRoutes":            SetupParentTuitionRoutes,
	"SetupPlatformFeeRoutes":              SetupPlatformFeeRoutes,
	"SetupPortfolioRoutes":                SetupPortfolioRoutes,
	"SetupPublicTeacherProfileRoutes":     SetupPublicTeacherProfileRoutes,
	"SetupReportModerationRoutes":         SetupReportModerationRoutes,
	"SetupSessionEvaluationRoutes":        SetupSessionEvaluationRoutes,
	"SetupStudentInsightRoutes":           SetupStudentInsightRoutes,
	"SetupStudentMyClassesRoutes":         SetupStudentMyClassesRoutes,
	"SetupStudyAINotesRoutes":             SetupStudyAINotesRoutes,
	"SetupStudyAssistRoutes":              SetupStudyAssistRoutes,
	"SetupStudyInterventionRoutes":        SetupStudyInterventionRoutes,
	"SetupStudyTranscriptIngestRoute":     SetupStudyTranscriptIngestRoute,
	"SetupTeacherAnalyticsOverviewRoutes": SetupTeacherAnalyticsOverviewRoutes,
	"SetupTeacherContactRoutes":           SetupTeacherContactRoutes,
	"SetupTeacherLeaveRequestRoutes":      SetupTeacherLeaveRequestRoutes,
	"SetupTeacherLeaveReviewRoutes":       SetupTeacherLeaveReviewRoutes,
	"SetupWishlistRoutes":                 SetupWishlistRoutes,
	"SetupWithdrawalRoutes":               SetupWithdrawalRoutes,
}

// platformFeeDirectAppRoutes: route internal/app đăng ký thẳng trên fiberApp (không qua router.Setup*). Đối chiếu mã nguồn ở
// TestPlatformFeeLockInventory_CoversAppRouterSetups.
var platformFeeDirectAppRoutes = []string{"GET /api/ws"}

// platformFeeAllowedWriteRoutes: route ghi mà đối tác đang khoá vẫn gọi được (nằm dưới tiền tố allow-list). Tập đóng.
// Gồm: đóng phí (/platform-fee), admin phí sàn, đăng nhập / hồ sơ / đổi vai (/auth), thông báo.
var platformFeeAllowedWriteRoutes = []string{
	"DELETE /api/admin/platform-fee/subscriptions/:id",
	"DELETE /api/admin/platform-fee/tiers/:id",
	"DELETE /api/auth/linked-accounts/:provider",
	"DELETE /api/auth/me",
	"DELETE /api/auth/me/profiles/:id",
	"DELETE /api/notifications/:id",
	"DELETE /api/notifications/devices",
	"PATCH /api/notifications/:id/read",
	"PATCH /api/notifications/read-all",
	"POST /api/admin/platform-fee/invoices/:id/verify",
	"POST /api/admin/platform-fee/payment-reviews/:id/resolve",
	"POST /api/admin/platform-fee/subscriptions",
	"POST /api/admin/platform-fee/tiers",
	"POST /api/auth/login",
	"POST /api/auth/logout",
	"POST /api/auth/logout-all",
	"POST /api/auth/me/delete-otp",
	"POST /api/auth/me/profiles",
	"POST /api/auth/oauth/exchange",
	"POST /api/auth/refresh-token",
	"POST /api/auth/register",
	"POST /api/auth/register/request",
	"POST /api/auth/register/resend-otp",
	"POST /api/auth/reset-password",
	"POST /api/auth/reset-password/request",
	"POST /api/auth/select-org",
	"POST /api/auth/select-role",
	"POST /api/auth/switch-role",
	"POST /api/notifications/devices",
	"POST /api/notifications/send",
	"POST /api/platform-fee/invoices",
	"POST /api/platform-fee/invoices/:id/verify",
	"PUT /api/admin/platform-fee/tiers/:id",
	"PUT /api/auth/change-password",
	"PUT /api/auth/me",
	"PUT /api/notifications/settings",
}

type inventoryLockChecker struct{ locked map[string]bool }

func (f inventoryLockChecker) OwnerLocked(_ context.Context, ownerType string, id uuid.UUID) (bool, *time.Time) {
	return f.locked[ownerType+":"+id.String()], nil
}

// allAppRoutes dựng mọi route mà app.go đăng ký qua router (handler nil: chỉ cần bảng route).
func allAppRoutes(t *testing.T) []fiber.Route {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "inventory", JWTAccessExpiration: time.Minute, JWTRefreshExpiration: time.Hour}
	pc := middleware.NewPermissionChecker(nil, nil, nil, nil)
	app := fiber.New()
	call := func(name string, f any) {
		fn := reflect.ValueOf(f)
		args := make([]reflect.Value, fn.Type().NumIn())
		for i := range args {
			in := fn.Type().In(i)
			args[i] = reflect.Zero(in)
			switch {
			case in == reflect.TypeOf(app):
				args[i] = reflect.ValueOf(app)
			case in == reflect.TypeOf((*fiber.Router)(nil)).Elem():
				args[i] = reflect.ValueOf(app.Group("/api"))
			case in == reflect.TypeOf(cfg):
				args[i] = reflect.ValueOf(cfg)
			case in == reflect.TypeOf(pc):
				args[i] = reflect.ValueOf(pc)
			case in == reflect.TypeOf(rdb):
				args[i] = reflect.ValueOf(rdb)
			case in == reflect.TypeOf((*middleware.AuditRecorder)(nil)).Elem():
				args[i] = reflect.ValueOf(&auditSpyRouter{})
			case in.Kind() == reflect.Int:
				args[i] = reflect.ValueOf(60).Convert(in)
			}
		}
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("%s panic khi đăng ký route với handler nil: %v", name, r)
			}
		}()
		fn.Call(args)
	}
	call("SetupAllRoutes", SetupAllRoutes)
	names := make([]string, 0, len(platformFeeExtraSetups))
	for n := range platformFeeExtraSetups {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		call(n, platformFeeExtraSetups[n])
	}
	for _, r := range platformFeeDirectAppRoutes { // internal/app đăng ký thẳng trên fiberApp
		method, path, _ := strings.Cut(r, " ")
		app.Add(method, path, func(c *fiber.Ctx) error { return nil })
	}
	return app.GetRoutes(true)
}

var routeParamRE = regexp.MustCompile(`:[A-Za-z0-9_]+\??|\*|\+`)

func concretePath(p string) string {
	return routeParamRE.ReplaceAllStringFunc(p, func(string) string { return uuid.NewString() })
}

func TestPlatformFeeLockInventory_OrgReadOnlyTeacherFullLock(t *testing.T) {
	routes := allAppRoutes(t)
	if len(routes) < 300 {
		t.Fatalf("chỉ %d route: dựng router hỏng?", len(routes))
	}

	cfg := &config.Config{JWTSecret: "inventory-lock", JWTAccessExpiration: time.Hour, JWTRefreshExpiration: time.Hour}
	org, teacher := uuid.New(), uuid.New()
	lockApp := fiber.New()
	lockApp.Use(middleware.PlatformFeeLock(cfg, inventoryLockChecker{locked: map[string]bool{"ORG:" + org.String(): true, "TEACHER:" + teacher.String(): true}}))
	lockApp.All("/*", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })

	tok := func(user uuid.UUID, role string, orgID *uuid.UUID) string {
		s, _, err := utils.GenerateTokens(cfg, user, uuid.New(), role, orgID, 1)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	orgWorking := map[string]string{}
	for _, r := range []string{"ORG_OWNER", "ORG_ADMIN", "ORG_ACADEMIC", "ORG_ACCOUNTANT", "ORG_TEACHER"} {
		orgWorking[r] = tok(uuid.New(), r, &org)
	}
	learners := map[string]string{}
	for _, r := range []string{"ORG_STUDENT", "STUDENT", "PARENT"} {
		learners[r] = tok(uuid.New(), r, &org)
	}
	teacherTok := tok(teacher, "TEACHER", nil)

	send := func(method, path, token string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := lockApp.Test(req, -1)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 512)
		n, _ := resp.Body.Read(buf)
		return resp.StatusCode, string(buf[:n])
	}
	var method string // HEAD không có body: chỉ so status
	expired := func(status int, body string) bool {
		return status == fiber.StatusForbidden && (method == fiber.MethodHead || strings.Contains(body, middleware.PlatformFeeLockedCode))
	}

	var allowedWrites []string
	seen := map[string]bool{}
	for _, r := range routes {
		key := r.Method + " " + r.Path
		if seen[key] || r.Method == fiber.MethodOptions {
			continue
		}
		seen[key] = true
		method = r.Method
		path := concretePath(r.Path)
		allowed := middleware.PlatformFeeAllowedPath(strings.ToLower(path))
		read := r.Method == fiber.MethodGet || r.Method == fiber.MethodHead
		if !read && allowed {
			allowedWrites = append(allowedWrites, key)
		}

		for role, token := range orgWorking {
			status, body := send(r.Method, path, token)
			if want := !read && !allowed; want != expired(status, body) {
				t.Errorf("%s vai %s tổ chức khoá: %d %q, muốn khoá=%v", key, role, status, body, want)
			}
		}
		for role, token := range learners {
			if status, body := send(r.Method, path, token); expired(status, body) {
				t.Errorf("%s vai %s không được bị lớp khoá tổ chức chặn: %d %q", key, role, status, body)
			}
		}
		status, body := send(r.Method, path, teacherTok)
		if want := !allowed; want != expired(status, body) {
			t.Errorf("%s giảng viên hết hạn (khoá toàn bộ): %d %q, muốn khoá=%v", key, status, body, want)
		}
	}

	sort.Strings(allowedWrites)
	want := append([]string(nil), platformFeeAllowedWriteRoutes...)
	sort.Strings(want)
	if strings.Join(allowedWrites, "\n") != strings.Join(want, "\n") {
		t.Errorf("route ghi trong allow-list đổi (đối tác nợ phí ghi được qua đây). Cập nhật platformFeeAllowedWriteRoutes nếu cố ý:\n%s",
			`"`+strings.Join(allowedWrites, "\",\n\"")+`",`)
	}
}

// Mọi router.Setup* mà internal/app gọi phải có trong bảng dựng route ở trên (thêm nhóm route mới mà quên thì đỏ).
func TestPlatformFeeLockInventory_CoversAppRouterSetups(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "app", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("không đọc được internal/app: %v", err)
	}
	re := regexp.MustCompile(`router\.(Setup[A-Za-z0-9_]+)\(`)
	direct := regexp.MustCompile(`fiberApp\.(Get|Post|Put|Patch|Delete|All)\("(/api[^"]*)"`)
	knownDirect := map[string]bool{}
	for _, r := range platformFeeDirectAppRoutes {
		knownDirect[r] = true
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			if m[1] != "SetupAllRoutes" && platformFeeExtraSetups[m[1]] == nil {
				t.Errorf("%s gọi router.%s nhưng platformFeeExtraSetups chưa có: route của nó không được kiểm khoá phí sàn", filepath.Base(f), m[1])
			}
		}
		for _, m := range direct.FindAllStringSubmatch(string(src), -1) {
			key := strings.ToUpper(m[1]) + " " + m[2]
			if m[1] == "All" || !knownDirect[key] {
				t.Errorf("%s đăng ký thẳng %s nhưng platformFeeDirectAppRoutes chưa có: route không được kiểm khoá phí sàn", filepath.Base(f), key)
			}
		}
	}
}

// Lớp khoá phải gắn (fiberApp.Use) TRƯỚC mọi route trong app.go: route đăng ký trước Use không đi qua middleware đó.
func TestPlatformFeeLockInventory_LockMountedBeforeRoutes(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "app", "app.go"))
	if err != nil {
		t.Fatal(err)
	}
	code := string(src)
	lock := regexp.MustCompile(`fiberApp\.Use\(platformFee\.lockMiddleware\(`).FindStringIndex(code)
	if lock == nil {
		t.Fatal("app.go không còn gắn platformFee.lockMiddleware bằng fiberApp.Use")
	}
	routes := regexp.MustCompile(`fiberApp\.(Get|Post|Put|Patch|Delete|All|Add|Group|Route|Mount)\(|router\.Setup[A-Za-z0-9_]+\(|register[A-Za-z0-9_]*Routes\(fiberApp`).FindAllStringIndex(code, -1)
	if len(routes) == 0 {
		t.Fatal("không tìm thấy chỗ đăng ký route trong app.go")
	}
	for _, r := range routes {
		if r[0] < lock[0] {
			t.Errorf("app.go đăng ký route %q trước lớp khoá phí sàn", code[r[0]:r[1]])
		}
	}
}
