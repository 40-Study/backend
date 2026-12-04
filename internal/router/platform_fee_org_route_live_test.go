package router

// GD0 B0e: phí sàn của tổ chức đi bằng HTTP qua route THẬT (PlatformFeeLock gắn cấp app -> AuthMiddleware ->
// PermissionChecker THẬT -> handler THẬT -> service THẬT -> Postgres THẬT, schema tạm).
//
//   - Ai có ORG_PLATFORM_FEE_MANAGE qua org role (kế toán) xem và đóng phí của tổ chức đang chọn, kể cả khi tổ chức
//     đang bị khoá; đóng xong thì mở khoá.
//   - ORG_FINANCE_VIEW chỉ xem (GET), không tạo / đóng hoá đơn. Giáo vụ (không có quyền phí sàn) không xem, không tạo.
//   - Tổ chức hết hạn: vai làm việc cho tổ chức chỉ đọc (GET qua lớp khoá, POST 403 PLATFORM_FEE_EXPIRED).

import (
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/grpc"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
	"study.com/v1/internal/utils"
)

type pfRouteBank struct {
	mu   sync.Mutex
	txns map[string][]grpc.BankTransaction
}

func (b *pfRouteBank) pay(code, amount string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		loc = time.FixedZone("ICT", 7*3600)
	}
	if b.txns == nil {
		b.txns = map[string][]grpc.BankTransaction{}
	}
	b.txns[code] = append(b.txns[code], grpc.BankTransaction{TransactionID: "PF-ROUTE-" + uuid.NewString()[:8], Amount: amount,
		Currency: "VND", Description: "40STUDY " + code, TransactionDate: time.Now().In(loc).Format("02/01/2006 15:04:05")})
}

func (b *pfRouteBank) CheckTransaction(_ context.Context, code string, _, _ time.Time) (*grpc.CheckTransactionResult, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.txns[code]) == 0 {
		return &grpc.CheckTransactionResult{Found: false}, nil
	}
	return &grpc.CheckTransactionResult{Found: true, Transactions: append([]grpc.BankTransaction(nil), b.txns[code]...)}, nil
}

func (b *pfRouteBank) IsHealthy(context.Context) (bool, error) { return true, nil }

type pfRouteNotes struct{}

func (pfRouteNotes) SendNotification(dto.CreateNotificationDTO) error { return nil }

type pfOrgRouteEnv struct {
	app    *fiber.App
	bank   *pfRouteBank
	org    model.Organization
	tokens map[string]string // tên vai -> access token của người giữ vai đó trong tổ chức
}

func newPFOrgRouteEnv(t *testing.T) *pfOrgRouteEnv {
	t.Helper()
	db := pgtest.IsolatedSchema(t, database.Migrate)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{JWTSecret: "b0e-platform-fee-route-secret", JWTAccessExpiration: 15 * time.Minute, JWTRefreshExpiration: 7 * 24 * time.Hour}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	perm := func(name string) model.Permission {
		p := model.Permission{Name: name}
		must(db.Where("name = ?", name).FirstOrCreate(&p).Error)
		return p
	}
	feeManage, financeView, classesManage := perm("ORG_PLATFORM_FEE_MANAGE"), perm("ORG_FINANCE_VIEW"), perm("ORG_CLASSES_MANAGE")

	e := &pfOrgRouteEnv{bank: &pfRouteBank{}, tokens: map[string]string{}}
	e.org = model.Organization{Name: "B0e org " + uuid.NewString()[:6]}
	must(db.Create(&e.org).Error)

	token := func(u model.User, role string) string {
		tok, _, err := utils.GenerateTokens(cfg, u.ID, uuid.New(), role, &e.org.ID, 1)
		must(err)
		return tok
	}
	member := func(roleName string, perms ...model.Permission) {
		r := model.Role{Name: roleName, OrganizationID: &e.org.ID, Status: model.RoleStatusActive}
		must(db.Create(&r).Error)
		for _, p := range perms {
			must(db.Create(&model.RolePermission{RoleID: r.ID, PermissionID: p.ID}).Error)
		}
		u := model.User{Email: "b0e-" + uuid.NewString()[:8] + "@40study.test", PasswordHash: "x", UserName: "b0e" + uuid.NewString()[:8], IsActive: true}
		must(db.Create(&u).Error)
		must(rdb.Set(context.Background(), constants.KeyUserVersion(u.ID.String()), 1, 0).Err())
		must(db.Create(&model.UserOrganizationRole{UserID: u.ID, RoleID: r.ID, OrganizationID: e.org.ID, Status: model.UserOrgRoleStatusActive}).Error)
		e.tokens[roleName] = token(u, roleName)
	}
	member("ORG_OWNER", feeManage, financeView, classesManage)
	member("ORG_ADMIN", feeManage, financeView, classesManage)
	member("ORG_ACADEMIC", classesManage)
	member("ORG_ACCOUNTANT", feeManage, financeView)
	member("KE_TOAN_XEM", financeView) // vai tuỳ chỉnh chỉ xem tài chính
	member("ORG_STUDENT")

	repo := repository.NewPlatformFeeRepository(db)
	lock := service.NewPlatformFeeLock(repo)
	svc := service.NewPlatformFeeService(repo, lock, e.bank, pfRouteNotes{})
	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(db), repository.NewSystemRoleRepository(db),
		repository.NewUserOrganizationRoleRepository(db), repository.NewRoleRepository(db))

	// Tổ chức đã gán mức và đã quá hạn (dữ liệu như sau khi hết kỳ).
	ctx := context.Background()
	tier, err := svc.CreateTier(ctx, dto.PlatformFeeTierRequest{Target: model.PlatformFeeTargetOrg, Name: "B0e " + uuid.NewString()[:6],
		Scale: "<= 50 học viên", MonthlyPrice: decimal.RequireFromString("500000"), QuarterlyPrice: decimal.RequireFromString("1350000"), YearlyPrice: decimal.RequireFromString("4800000")})
	must(err)
	sub, err := svc.Assign(ctx, uuid.New(), dto.PlatformFeeAssignRequest{OwnerType: model.PlatformFeeTargetOrg, OwnerID: e.org.ID,
		TierID: tier.ID, Period: model.PlatformFeePeriodMonthly, ForceShortNotice: true})
	must(err)
	must(db.Model(&model.PlatformSubscription{}).Where("id = ?", sub.ID).Update("paid_until", time.Now().Add(-48*time.Hour)).Error)
	lock.Invalidate(model.PlatformFeeTargetOrg, e.org.ID)

	app := fiber.New()
	app.Use(middleware.PlatformFeeLock(cfg, lock))
	SetupPlatformFeeRoutes(app.Group("/api"), cfg, handler.NewPlatformFeeHandler(svc), rdb, pc, &auditSpyRouter{})
	// Route ghi giả để thấy lớp khoá: không bị khoá thì tới đây (200).
	app.Post("/api/b0e/write", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	app.Get("/api/b0e/read", func(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) })
	e.app = app
	return e
}

func (e *pfOrgRouteEnv) call(t *testing.T, method, path, role, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+e.tokens[role])
	resp, err := e.app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

func TestPlatformFeeOrgRoutes_ReadOnlyLockAndWhoCanPay(t *testing.T) {
	e := newPFOrgRouteEnv(t)
	workingRoles := []string{"ORG_OWNER", "ORG_ADMIN", "ORG_ACADEMIC", "ORG_ACCOUNTANT"}

	// Tổ chức đang khoá: vai làm việc chỉ đọc.
	for _, role := range workingRoles {
		if got, _ := e.call(t, "GET", "/api/b0e/read", role, ""); got != fiber.StatusOK {
			t.Errorf("%s GET khi tổ chức khoá: %d, muốn 200 (chỉ đọc)", role, got)
		}
		got, body := e.call(t, "POST", "/api/b0e/write", role, "{}")
		if got != fiber.StatusForbidden || body["code"] != middleware.PlatformFeeLockedCode || body["owner_type"] != "ORG" {
			t.Errorf("%s POST khi tổ chức khoá: %d %v, muốn 403 %s", role, got, body, middleware.PlatformFeeLockedCode)
		}
	}
	if got, _ := e.call(t, "POST", "/api/b0e/write", "ORG_STUDENT", "{}"); got != fiber.StatusOK {
		t.Errorf("học viên tổ chức không bị khoá ở tầng API: %d", got)
	}

	// Quyền xem / đóng phí (nhóm phí sàn nằm trong allow-list nên khoá không chặn).
	for role, want := range map[string]int{"ORG_OWNER": 200, "ORG_ADMIN": 200, "ORG_ACCOUNTANT": 200, "KE_TOAN_XEM": 200, "ORG_ACADEMIC": 403} {
		if got, body := e.call(t, "GET", "/api/platform-fee/me", role, ""); got != want {
			t.Errorf("%s GET /platform-fee/me: %d %v, muốn %d", role, got, body, want)
		}
		if got, _ := e.call(t, "GET", "/api/platform-fee/invoices", role, ""); got != want {
			t.Errorf("%s GET /platform-fee/invoices: %d, muốn %d", role, got, want)
		}
	}
	for _, role := range []string{"ORG_ACADEMIC", "KE_TOAN_XEM", "ORG_STUDENT"} {
		got, body := e.call(t, "POST", "/api/platform-fee/invoices", role, `{"period":"MONTHLY"}`)
		if got != fiber.StatusForbidden || body["code"] != "PLATFORM_FEE_NOT_PARTNER" {
			t.Errorf("%s tạo hoá đơn: %d %v, muốn 403 PLATFORM_FEE_NOT_PARTNER", role, got, body)
		}
	}

	// Kế toán tạo hoá đơn của tổ chức và đóng phí khi tổ chức đang khoá.
	got, body := e.call(t, "POST", "/api/platform-fee/invoices", "ORG_ACCOUNTANT", `{"period":"MONTHLY"}`)
	if got != fiber.StatusCreated {
		t.Fatalf("kế toán tạo hoá đơn: %d %v", got, body)
	}
	inv, _ := body["data"].(map[string]any)
	if inv["owner_type"] != model.PlatformFeeTargetOrg || inv["owner_id"] != e.org.ID.String() {
		t.Fatalf("hoá đơn phải thuộc tổ chức đang chọn: %v", inv)
	}
	invID, code := inv["id"].(string), inv["payment_code"].(string)
	// Người chỉ xem thấy hoá đơn nhưng không kiểm tra thanh toán được; giáo vụ không thấy.
	if got, _ := e.call(t, "GET", "/api/platform-fee/invoices/"+invID, "KE_TOAN_XEM", ""); got != fiber.StatusOK {
		t.Errorf("ORG_FINANCE_VIEW xem hoá đơn: %d, muốn 200", got)
	}
	if got, _ := e.call(t, "GET", "/api/platform-fee/invoices/"+invID, "ORG_ACADEMIC", ""); got != fiber.StatusForbidden {
		t.Errorf("giáo vụ xem hoá đơn: %d, muốn 403", got)
	}
	if got, _ := e.call(t, "POST", "/api/platform-fee/invoices/"+invID+"/verify", "KE_TOAN_XEM", "{}"); got != fiber.StatusForbidden {
		t.Errorf("ORG_FINANCE_VIEW kiểm tra thanh toán: %d, muốn 403", got)
	}

	e.bank.pay(code, "500000")
	got, body = e.call(t, "POST", "/api/platform-fee/invoices/"+invID+"/verify", "ORG_ACCOUNTANT", "{}")
	paid, _ := body["data"].(map[string]any)
	if got != fiber.StatusOK || paid["status"] != model.PlatformInvoicePaid {
		t.Fatalf("kế toán đóng phí: %d %v, muốn 200 PAID", got, body)
	}
	// Đã đóng: tổ chức mở khoá, các vai ghi lại được.
	for _, role := range workingRoles {
		if got, body := e.call(t, "POST", "/api/b0e/write", role, "{}"); got != fiber.StatusOK {
			t.Errorf("%s POST sau khi đóng phí: %d %v, muốn 200", role, got, body)
		}
	}
}
