package router

// ORG-3.1 (Postgres + route thật): GET /organizations/:organization_id/wallet và /wallet/transactions.
//   - ORG_OWNER / ORG_ADMIN / ORG_ACCOUNTANT (ORG_FINANCE_VIEW) đọc được số dư và sổ cái;
//   - ORG_ACADEMIC, ORG_TEACHER, ORG_STUDENT: 403;
//   - người ngoài tổ chức (chủ tổ chức B, chủ A đang chọn tổ chức B, user không có vai tổ chức): 403, không lộ số liệu.

import (
	"context"
	"encoding/json"
	"strings"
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

func TestOrgWalletRoutes_FinanceReadersOnlyAndNoCrossOrgLeak(t *testing.T) {
	e := newGD0RouteEnv(t)
	a := e.orgA
	b := model.Organization{Name: "ORG-3.1 route B " + uuid.NewString()[:6]}
	e.must(e.db.Create(&b).Error)
	if _, err := repository.BackfillOrgRolePermissions(context.Background(), e.db); err != nil {
		t.Fatal(err)
	}

	toks := map[string]string{}
	for _, r := range []string{repository.OrgOwnerRoleName, repository.OrgAdminRoleName, repository.OrgAccountantRoleName,
		repository.OrgAcademicRoleName, repository.OrgTeacherRoleName, repository.OrgStudentRoleName} {
		u := e.user(r)
		e.grant(u, a, e.role(a, r))
		toks[r] = e.token(u, r, &a.ID)
	}
	ownerB := e.user("ownerB")
	e.grant(ownerB, b, e.role(b, repository.OrgOwnerRoleName))
	ownerBTok := e.token(ownerB, repository.OrgOwnerRoleName, &b.ID)
	// Chủ A cũng là thành viên B nhưng token đang chọn B: không mượn quyền A.
	ownerA := e.user("ownerA")
	e.grant(ownerA, a, e.role(a, repository.OrgOwnerRoleName))
	e.grant(ownerA, b, e.role(b, repository.OrgTeacherRoleName))
	ownerAInB := e.token(ownerA, repository.OrgTeacherRoleName, &b.ID)
	stranger := e.user("stranger")
	strangerTok := e.token(stranger, repository.OrgOwnerRoleName, &a.ID)

	// Sổ cái của A: một sale 449.100 và một refund -449.100 của đơn khác, thêm một sale của B không được lẫn vào.
	wallet := model.OrgWallet{OrganizationID: a.ID, Currency: "VND"}
	e.must(e.db.Create(&wallet).Error)
	row := func(typ string, amount int64) model.OrgWalletTransaction {
		return model.OrgWalletTransaction{WalletID: wallet.ID, OrganizationID: a.ID, OrderID: uuid.New(), OrderItemID: uuid.New(), CourseID: uuid.New(),
			Type: typ, GrossAmount: decimal.NewFromInt(amount), Amount: decimal.NewFromInt(amount), Currency: "VND"}
	}
	for _, r := range []model.OrgWalletTransaction{row("sale", 449100), row("sale", 100000), row("refund", -100000)} {
		e.must(e.db.Create(&r).Error)
	}
	other := model.OrgWallet{OrganizationID: b.ID, Currency: "VND"}
	e.must(e.db.Create(&other).Error)
	foreign := row("sale", 999999)
	foreign.WalletID, foreign.OrganizationID = other.ID, b.ID
	e.must(e.db.Create(&foreign).Error)

	pc := middleware.NewPermissionChecker(repository.NewUserSystemRoleRepository(e.db), repository.NewSystemRoleRepository(e.db),
		repository.NewUserOrganizationRoleRepository(e.db), repository.NewRoleRepository(e.db))
	e.app = fiber.New()
	SetupOrgWalletRoutes(e.app.Group("/api"), e.cfg, handler.NewOrgWalletHandler(service.NewOrgWalletService(repository.NewOrgWalletRepository(e.db))), e.rdb, pc)

	base := "/api/organizations/" + a.ID.String() + "/wallet"
	for _, r := range []string{repository.OrgOwnerRoleName, repository.OrgAdminRoleName, repository.OrgAccountantRoleName} {
		status, raw := e.do(toks[r], "GET", base, "")
		var w struct {
			Data struct {
				Balance    string `json:"balance"`
				EntryCount int64  `json:"entry_count"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(raw), &w)
		if status != fiber.StatusOK || w.Data.Balance != "449100" || w.Data.EntryCount != 3 {
			t.Errorf("%s GET wallet: %d %s, muốn 200 số dư 449100 và 3 bút toán", r, status, raw)
		}
		status, raw = e.do(toks[r], "GET", base+"/transactions?page=1&limit=2", "")
		var l struct {
			Data struct {
				Transactions []json.RawMessage `json:"transactions"`
				TotalCount   int64             `json:"total_count"`
			} `json:"data"`
		}
		_ = json.Unmarshal([]byte(raw), &l)
		if status != fiber.StatusOK || len(l.Data.Transactions) != 2 || l.Data.TotalCount != 3 {
			t.Errorf("%s GET transactions: %d %s, muốn 200, 2 dòng, tổng 3", r, status, raw)
		}
	}

	denied := map[string]string{
		"giáo vụ": toks[repository.OrgAcademicRoleName], "giảng viên": toks[repository.OrgTeacherRoleName],
		"học viên": toks[repository.OrgStudentRoleName], "chủ B": ownerBTok, "chủ A đang chọn B": ownerAInB,
		"người ngoài": strangerTok,
	}
	for name, tok := range denied {
		for _, p := range []string{base, base + "/transactions"} {
			if status, raw := e.do(tok, "GET", p, ""); status != fiber.StatusForbidden {
				t.Errorf("%s GET %s: %d %s, muốn 403", name, p, status, raw)
			}
		}
	}
	// Chủ B đọc ví của chính B: chỉ thấy số của B.
	status, raw := e.do(ownerBTok, "GET", "/api/organizations/"+b.ID.String()+"/wallet", "")
	if status != fiber.StatusOK || !strings.Contains(raw, `"balance":"999999"`) {
		t.Errorf("chủ B đọc ví B: %d %s, muốn 200 số dư 999999", status, raw)
	}
	if status, _ := e.do(toks[repository.OrgOwnerRoleName], "GET", "/api/organizations/not-a-uuid/wallet", ""); status != fiber.StatusBadRequest && status != fiber.StatusForbidden {
		t.Errorf("id tổ chức sai: %d, muốn 400 hoặc 403", status)
	}
}
