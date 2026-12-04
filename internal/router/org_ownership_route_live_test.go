package router

// GD0 B0d (Postgres + route thật + miniredis): hồ sơ tổ chức và chuyển quyền sở hữu tổ chức qua OTP.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type ownershipFeeLock struct{ locked atomic.Bool }

func (f *ownershipFeeLock) OwnerLocked(_ context.Context, ownerType string, _ uuid.UUID) (bool, *time.Time) {
	return ownerType == model.PlatformFeeTargetOrg && f.locked.Load(), nil
}

type ownershipEnv struct {
	*gd0RouteEnv
	svc   *service.OrgOwnershipTransferService
	auth  *service.AuthService
	fee   *ownershipFeeLock
	audit *auditSpyRouter
	otps  chan string
}

func newOwnershipEnv(t *testing.T) *ownershipEnv {
	t.Helper()
	e := &ownershipEnv{gd0RouteEnv: newGD0RouteEnv(t), fee: &ownershipFeeLock{}, audit: &auditSpyRouter{}, otps: make(chan string, 16)}
	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	userRepo := repository.NewUserRepository(e.db)
	e.auth = service.NewAuthService(e.cfg, userRepo, repository.NewRoleRepository(e.db), uorRepo, nil, nil, nil, e.rdb)
	e.auth.SetTeacherMoneyReader(repository.NewWalletRepository(e.db))
	e.svc = service.NewOrgOwnershipTransferService(uorRepo, repository.NewOrganizationRepository(e.db), userRepo, e.rdb, e.fee, e.auth, e.cfg)
	e.svc.SetOTPSender(func(_, _, _, otp string) error { e.otps <- otp; return nil })
	SetupOrgOwnershipRoutes(e.app.Group("/api"), e.cfg, handler.NewOrgOwnershipTransferHandler(e.svc), e.rdb, e.audit)
	return e
}

func (e *ownershipEnv) verified(name string) model.User {
	e.t.Helper()
	u := e.user(name)
	e.must(e.db.Model(&model.User{}).Where("id = ?", u.ID).Update("is_verified", true).Error)
	return u
}

func (e *ownershipEnv) otp() string {
	e.t.Helper()
	select {
	case v := <-e.otps:
		return v
	case <-time.After(3 * time.Second):
		e.t.Fatal("không nhận được OTP")
		return ""
	}
}

// ownersOf: chủ tổ chức đang hiệu lực (tên vai ORG_OWNER, gán active, tài khoản hoạt động).
func (e *ownershipEnv) ownersOf(org model.Organization) []uuid.UUID {
	e.t.Helper()
	var ids []uuid.UUID
	e.must(e.db.Raw(`SELECT uor.user_id FROM user_organization_roles uor
JOIN roles r ON r.id = uor.role_id AND r.name = 'ORG_OWNER'
JOIN users u ON u.id = uor.user_id AND u.is_active
WHERE uor.organization_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL`, org.ID).Scan(&ids).Error)
	return ids
}

func (e *ownershipEnv) hasActiveRole(u model.User, org model.Organization, name string) bool {
	e.t.Helper()
	var n int64
	e.must(e.db.Raw(`SELECT count(*) FROM user_organization_roles uor JOIN roles r ON r.id = uor.role_id AND r.name = ?
WHERE uor.organization_id = ? AND uor.user_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL`, name, org.ID, u.ID).Scan(&n).Error)
	return n > 0
}

func (e *ownershipEnv) userVersion(u model.User) string {
	v, _ := e.rdb.Get(context.Background(), constants.KeyUserVersion(u.ID.String())).Result()
	return v
}

func transferBody(to model.User, keep string) string {
	b, _ := json.Marshal(map[string]string{"target_user_id": to.ID.String(), "keep_as": keep})
	return string(b)
}

func TestOrgOwnershipRoute_ChuyenQuyenThanhCong_Postgres(t *testing.T) {
	for _, keep := range []string{dto.OwnershipKeepAsAdmin, dto.OwnershipKeepAsNone} {
		t.Run(keep, func(t *testing.T) {
			e := newOwnershipEnv(t)
			a := e.orgA
			owner, target := e.verified("owner"), e.verified("target")
			e.grant(owner, a, e.role(a, repository.OrgOwnerRoleName))
			e.grant(owner, a, e.role(a, repository.OrgTeacherRoleName)) // vai khác của người chuyển giữ nguyên
			e.grant(target, a, e.role(a, repository.OrgTeacherRoleName))
			ownerTok := e.token(owner, "ORG_OWNER", &a.ID)
			targetTok := e.token(target, "ORG_TEACHER", &a.ID)
			path := "/api/organizations/" + a.ID.String() + "/ownership-transfer"

			if status, raw := e.do(ownerTok, "POST", path, transferBody(target, keep)); status != fiber.StatusCreated {
				t.Fatalf("tạo yêu cầu: %d %s", status, raw)
			}
			otp := e.otp()
			if status, raw := e.do(targetTok, "GET", path, ""); status != fiber.StatusOK {
				t.Fatalf("người nhận xem yêu cầu: %d %s", status, raw)
			}
			vOwner, vTarget := e.userVersion(owner), e.userVersion(target)
			status, raw := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+otp+`"}`)
			if status != fiber.StatusOK {
				t.Fatalf("nhận: %d %s", status, raw)
			}
			if got := e.ownersOf(a); len(got) != 1 || got[0] != target.ID {
				t.Fatalf("chủ sau khi chuyển = %v, muốn chỉ %s", got, target.ID)
			}
			if e.hasActiveRole(owner, a, repository.OrgAdminRoleName) != (keep == dto.OwnershipKeepAsAdmin) {
				t.Errorf("keep_as=%s: người chuyển có ORG_ADMIN = %v", keep, !(keep == dto.OwnershipKeepAsAdmin))
			}
			if !e.hasActiveRole(owner, a, repository.OrgTeacherRoleName) || !e.hasActiveRole(target, a, repository.OrgTeacherRoleName) {
				t.Error("vai khác của hai người phải giữ nguyên")
			}
			if e.userVersion(owner) == vOwner || e.userVersion(target) == vTarget {
				t.Error("user_version của cả hai người phải tăng")
			}
			// Nhật ký: tạo + nhận, gắn tổ chức.
			var actions []string
			for _, en := range e.audit.take() {
				if en.OrganizationID == nil || *en.OrganizationID != a.ID {
					t.Errorf("dòng %s không gắn tổ chức: %+v", en.Action, en)
				}
				actions = append(actions, en.Action)
			}
			if len(actions) != 2 || actions[0] != model.AuditActionOrganizationOwnershipTransferRequest || actions[1] != model.AuditActionOrganizationOwnershipTransferAccept {
				t.Errorf("nhật ký = %v", actions)
			}

			// Chủ cũ: không còn là chủ, chuyển tiếp bị 403; xoá tài khoản được (không còn là chủ duy nhất).
			// Token cũ hết hiệu lực ngay (đổi vai), token mới (version hiện tại) dùng tiếp được.
			if status, raw := e.do(ownerTok, "GET", path, ""); status != fiber.StatusUnauthorized {
				t.Errorf("token cũ của chủ cũ: %d %s, muốn 401", status, raw)
			}
			ver, err := strconv.ParseInt(e.userVersion(owner), 10, 64)
			e.must(err)
			newOwnerTok, _, err := utils.GenerateTokens(e.cfg, owner.ID, uuid.New(), "ORG_OWNER", &a.ID, ver)
			e.must(err)
			if status, raw := e.do(newOwnerTok, "POST", path, transferBody(target, keep)); status != fiber.StatusForbidden || gd0Code(raw) != "ORG_OWNER_ONLY" {
				t.Errorf("chủ cũ chuyển tiếp: %d %s, muốn 403 ORG_OWNER_ONLY", status, raw)
			}
			hash, err := utils.HashPassword("Demo@123")
			e.must(err)
			e.must(e.db.Model(&model.User{}).Where("id IN ?", []uuid.UUID{owner.ID, target.ID}).Update("password_hash", hash).Error)
			if err := e.auth.DeleteAccount(context.Background(), target.ID, dto.DeleteAccountDto{Password: "Demo@123"}); !errors.Is(err, service.ErrLastOrgOwner) {
				t.Errorf("chủ mới (duy nhất) xoá tài khoản: err = %v, muốn LAST_ORG_OWNER", err)
			}
			if err := e.auth.DeleteAccount(context.Background(), owner.ID, dto.DeleteAccountDto{Password: "Demo@123"}); err != nil {
				t.Errorf("chủ cũ xoá tài khoản: %v", err)
			}
		})
	}
}

func TestOrgOwnershipRoute_ChanCacTruongHop_Postgres(t *testing.T) {
	e := newOwnershipEnv(t)
	a := e.orgA
	owner, orgAdmin, target, unverified, stranger, admin := e.verified("owner"), e.verified("orgadmin"), e.verified("target"), e.user("unverified"), e.verified("stranger"), e.verified("admin")
	e.grant(owner, a, e.role(a, repository.OrgOwnerRoleName))
	e.grant(orgAdmin, a, e.role(a, repository.OrgAdminRoleName))
	e.grant(target, a, e.role(a, repository.OrgTeacherRoleName))
	e.grant(unverified, a, e.role(a, repository.OrgTeacherRoleName))
	var sys model.SystemRole
	e.must(e.db.Where("name = ?", "SYSTEM_ADMIN").First(&sys).Error)
	e.must(e.db.Create(&model.UserSystemRole{UserID: admin.ID, SystemRoleID: sys.ID, Status: model.UserSystemRoleStatusActive}).Error)
	ownerTok := e.token(owner, "ORG_OWNER", &a.ID)
	path := "/api/organizations/" + a.ID.String() + "/ownership-transfer"

	for _, c := range []struct {
		name, tok, body string
		status          int
		code            string
	}{
		{"ORG_ADMIN tạo yêu cầu", e.token(orgAdmin, repository.OrgAdminRoleName, &a.ID), transferBody(target, "none"), 403, "ORG_OWNER_ONLY"},
		{"quản trị hệ thống tạo yêu cầu", e.token(admin, "SYSTEM_ADMIN", nil), transferBody(target, "none"), 403, "ORG_OWNER_ONLY"},
		{"người nhận không là thành viên", ownerTok, transferBody(stranger, "none"), 400, "TRANSFER_TARGET_NOT_MEMBER"},
		{"người nhận chưa xác minh", ownerTok, transferBody(unverified, "none"), 400, "TRANSFER_TARGET_UNVERIFIED"},
		{"chuyển cho chính mình", ownerTok, transferBody(owner, "none"), 400, "TRANSFER_TARGET_SELF"},
		{"keep_as sai", ownerTok, `{"target_user_id":"` + target.ID.String() + `","keep_as":"ORG_OWNER"}`, 400, "ERR_VALIDATION"},
	} {
		if status, raw := e.do(c.tok, "POST", path, c.body); status != c.status || gd0Code(raw) != c.code {
			t.Errorf("%s: %d %s, muốn %d %s", c.name, status, raw, c.status, c.code)
		}
	}
	if n := len(e.otps); n != 0 {
		t.Fatalf("yêu cầu bị chặn mà vẫn gửi %d mã", n)
	}

	// Hết hạn phí sàn: 403 PLATFORM_FEE_EXPIRED.
	e.fee.locked.Store(true)
	if status, raw := e.do(ownerTok, "POST", path, transferBody(target, "none")); status != fiber.StatusForbidden || gd0Code(raw) != "PLATFORM_FEE_EXPIRED" {
		t.Errorf("hết hạn phí sàn: %d %s", status, raw)
	}
	e.fee.locked.Store(false)

	// Huỷ: ORG_ADMIN không huỷ được, chủ huỷ được (có nhật ký), nhận sau khi huỷ: 404.
	if status, raw := e.do(ownerTok, "POST", path, transferBody(target, "none")); status != fiber.StatusCreated {
		t.Fatalf("tạo yêu cầu: %d %s", status, raw)
	}
	otp := e.otp()
	if status, raw := e.do(e.token(orgAdmin, repository.OrgAdminRoleName, &a.ID), "DELETE", path, ""); status != fiber.StatusForbidden {
		t.Errorf("ORG_ADMIN huỷ: %d %s", status, raw)
	}
	if status, raw := e.do(ownerTok, "DELETE", path, ""); status != fiber.StatusOK {
		t.Fatalf("chủ huỷ: %d %s", status, raw)
	}
	targetTok := e.token(target, "ORG_TEACHER", &a.ID)
	if status, raw := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+otp+`"}`); status != fiber.StatusNotFound || gd0Code(raw) != "TRANSFER_NOT_FOUND" {
		t.Errorf("nhận sau khi huỷ: %d %s", status, raw)
	}
	entries := e.audit.take()
	if last := entries[len(entries)-1]; last.Action != model.AuditActionOrganizationOwnershipTransferCancel || last.OrganizationID == nil || *last.OrganizationID != a.ID {
		t.Errorf("nhật ký huỷ: %+v", last)
	}

	// Sai mã 5 lần: khoá.
	if status, raw := e.do(ownerTok, "POST", path, transferBody(target, "none")); status != fiber.StatusCreated {
		t.Fatalf("tạo lại: %d %s", status, raw)
	}
	otp = e.otp()
	bad := "000000"
	if otp == bad {
		bad = "111111"
	}
	for i := 1; i <= 5; i++ {
		status, raw := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+bad+`"}`)
		want := fiber.StatusBadRequest
		if i == 5 {
			want = fiber.StatusTooManyRequests
		}
		if status != want {
			t.Fatalf("lần sai %d: %d %s, muốn %d", i, status, raw, want)
		}
	}
	if status, raw := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+otp+`"}`); status != fiber.StatusNotFound {
		t.Errorf("mã đúng sau khi khoá: %d %s", status, raw)
	}
	if got := e.ownersOf(a); len(got) != 1 || got[0] != owner.ID {
		t.Fatalf("chủ phải giữ nguyên: %v", got)
	}

	// Hết hạn phí giữa chừng: nhận bị 403, không đổi chủ.
	if status, raw := e.do(ownerTok, "POST", path, transferBody(target, "none")); status != fiber.StatusCreated {
		t.Fatalf("tạo lại: %d %s", status, raw)
	}
	otp = e.otp()
	e.fee.locked.Store(true)
	if status, raw := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+otp+`"}`); status != fiber.StatusForbidden || gd0Code(raw) != "PLATFORM_FEE_EXPIRED" {
		t.Errorf("nhận khi hết hạn phí: %d %s", status, raw)
	}
	e.fee.locked.Store(false)

	// Người nhận rời tổ chức trước khi nhận: 409 TRANSFER_STALE, không đổi chủ.
	e.must(e.db.Model(&model.UserOrganizationRole{}).Where("user_id = ? AND organization_id = ?", target.ID, a.ID).Update("status", model.UserOrgRoleStatusInactive).Error)
	if status, raw := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+otp+`"}`); status != fiber.StatusConflict || gd0Code(raw) != "TRANSFER_STALE" {
		t.Errorf("người nhận đã rời: %d %s", status, raw)
	}
	if got := e.ownersOf(a); len(got) != 1 || got[0] != owner.ID {
		t.Fatalf("chủ phải giữ nguyên: %v", got)
	}
}

// Nhiều lượt nhận đồng thời bằng cùng mã: đúng một lượt chuyển, tổ chức đúng một chủ là người nhận.
func TestOrgOwnershipRoute_NhanDongThoi_Postgres(t *testing.T) {
	e := newOwnershipEnv(t)
	a := e.orgA
	owner, target := e.verified("owner"), e.verified("target")
	e.grant(owner, a, e.role(a, repository.OrgOwnerRoleName))
	e.grant(target, a, e.role(a, repository.OrgTeacherRoleName))
	path := "/api/organizations/" + a.ID.String() + "/ownership-transfer"
	if status, raw := e.do(e.token(owner, "ORG_OWNER", &a.ID), "POST", path, transferBody(target, dto.OwnershipKeepAsAdmin)); status != fiber.StatusCreated {
		t.Fatalf("tạo yêu cầu: %d %s", status, raw)
	}
	otp := e.otp()
	targetTok := e.token(target, "ORG_TEACHER", &a.ID)
	var ok atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if status, _ := e.do(targetTok, "POST", path+"/accept", `{"otp":"`+otp+`"}`); status == fiber.StatusOK {
				ok.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok.Load() != 1 {
		t.Fatalf("%d lượt nhận thành công, muốn 1", ok.Load())
	}
	if got := e.ownersOf(a); len(got) != 1 || got[0] != target.ID {
		t.Fatalf("chủ = %v, muốn %s", got, target.ID)
	}
}

// Bất biến "còn ít nhất một chủ": chuyển quyền chạy song song với gỡ vai chủ của người nhận vừa nhận / xoá tài khoản của
// người chuyển. Mọi lượt: tổ chức luôn còn ≥1 chủ đang hiệu lực.
func TestOrgOwnershipRepo_LuonConChu_Postgres(t *testing.T) {
	e := newOwnershipEnv(t)
	ctx := context.Background()
	uorRepo := repository.NewUserOrganizationRoleRepository(e.db)
	for i := 0; i < 5; i++ {
		org := model.Organization{Name: "GD0 B0d inv " + uuid.NewString()[:6]}
		e.must(e.db.Create(&org).Error)
		_, err := repository.BackfillOrgRolePermissions(ctx, e.db)
		e.must(err)
		owner, target := e.verified("inv-owner"), e.verified("inv-target")
		e.grant(owner, org, e.role(org, repository.OrgOwnerRoleName))
		e.grant(target, org, e.role(org, repository.OrgTeacherRoleName))
		hash, err := utils.HashPassword("Demo@123")
		e.must(err)
		e.must(e.db.Model(&model.User{}).Where("id = ?", owner.ID).Update("password_hash", hash).Error)

		var wg sync.WaitGroup
		var errs [2]error
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			errs[0] = uorRepo.TransferOrgOwnership(ctx, org.ID, owner.ID, target.ID, false)
		}()
		go func() {
			defer wg.Done()
			<-start
			errs[1] = e.auth.DeleteAccount(ctx, owner.ID, dto.DeleteAccountDto{Password: "Demo@123"})
		}()
		close(start)
		wg.Wait()
		for _, err := range errs {
			if err != nil && !errors.Is(err, service.ErrLastOrgOwner) && !errors.Is(err, repository.ErrOwnershipTransferStale) {
				t.Fatalf("lượt %d: %v", i, err)
			}
		}
		if got := e.ownersOf(org); len(got) < 1 {
			t.Fatalf("lượt %d: tổ chức mất hết chủ, errs=%v", i, errs)
		}
	}
	// Người nhận không hợp lệ (chưa xác minh): stale, không đổi gì.
	org := model.Organization{Name: "GD0 B0d stale " + uuid.NewString()[:6]}
	e.must(e.db.Create(&org).Error)
	_, err := repository.BackfillOrgRolePermissions(ctx, e.db)
	e.must(err)
	owner, unverified := e.verified("st-owner"), e.user("st-unverified")
	e.grant(owner, org, e.role(org, repository.OrgOwnerRoleName))
	e.grant(unverified, org, e.role(org, repository.OrgTeacherRoleName))
	if err := uorRepo.TransferOrgOwnership(ctx, org.ID, owner.ID, unverified.ID, true); !errors.Is(err, repository.ErrOwnershipTransferStale) {
		t.Fatalf("người nhận chưa xác minh: err = %v", err)
	}
	if got := e.ownersOf(org); len(got) != 1 || got[0] != owner.ID {
		t.Fatalf("chủ phải giữ nguyên: %v", got)
	}
	// Tổ chức tạm dừng: stale.
	e.must(e.db.Model(&model.User{}).Where("id = ?", unverified.ID).Update("is_verified", true).Error)
	e.must(e.db.Model(&model.Organization{}).Where("id = ?", org.ID).Update("status", "suspended").Error)
	if err := uorRepo.TransferOrgOwnership(ctx, org.ID, owner.ID, unverified.ID, true); !errors.Is(err, repository.ErrOwnershipTransferStale) {
		t.Fatalf("tổ chức tạm dừng: err = %v", err)
	}
	// Người nhận từng có bản gán ORG_OWNER đã thu hồi: bật lại (không vướng unique index).
	e.must(e.db.Model(&model.Organization{}).Where("id = ?", org.ID).Update("status", model.OrganizationStatusActive).Error)
	old := e.grant(unverified, org, e.role(org, repository.OrgOwnerRoleName))
	e.must(e.db.Model(&model.UserOrganizationRole{}).Where("id = ?", old.ID).Update("status", model.UserOrgRoleStatusInactive).Error)
	if err := uorRepo.TransferOrgOwnership(ctx, org.ID, owner.ID, unverified.ID, true); err != nil {
		t.Fatalf("bật lại bản gán cũ: %v", err)
	}
	if got := e.ownersOf(org); len(got) != 1 || got[0] != unverified.ID {
		t.Fatalf("chủ = %v", got)
	}
}

// Hồ sơ tổ chức: GET /profile cần ORG_PROFILE_MANAGE; PUT sửa múi giờ; trạng thái gửi kèm bị bỏ qua.
func TestOrgProfileRoute_Postgres(t *testing.T) {
	e := newOwnershipEnv(t)
	a := e.orgA
	orgAdmin, academic := e.verified("orgadmin"), e.verified("academic")
	e.grant(orgAdmin, a, e.role(a, repository.OrgAdminRoleName))
	e.grant(academic, a, e.role(a, repository.OrgAcademicRoleName))
	adminTok := e.token(orgAdmin, repository.OrgAdminRoleName, &a.ID)
	path := "/api/organizations/" + a.ID.String()

	if status, raw := e.do(e.token(academic, repository.OrgAcademicRoleName, &a.ID), "GET", path+"/profile", ""); status != fiber.StatusForbidden {
		t.Errorf("ORG_ACADEMIC xem hồ sơ: %d %s", status, raw)
	}
	if status, raw := e.do(adminTok, "PUT", path, `{"timezone":"Asia/Bangkok","status":"suspended","name":"Trung tâm mới `+uuid.NewString()[:4]+`"}`); status != fiber.StatusOK {
		t.Fatalf("sửa hồ sơ: %d %s", status, raw)
	}
	if status, raw := e.do(adminTok, "PUT", path, `{"timezone":"Mars/Olympus"}`); status != fiber.StatusBadRequest || gd0Code(raw) != "ERR_VALIDATION" {
		t.Errorf("múi giờ sai: %d %s", status, raw)
	}
	status, raw := e.do(adminTok, "GET", path+"/profile", "")
	var body struct {
		Data dto.OrganizationProfileDTO `json:"data"`
	}
	e.must(json.Unmarshal([]byte(raw), &body))
	if status != fiber.StatusOK || body.Data.Timezone == nil || *body.Data.Timezone != "Asia/Bangkok" || body.Data.Status != model.OrganizationStatusActive {
		t.Fatalf("hồ sơ: %d %s (status phải giữ active, timezone Asia/Bangkok)", status, raw)
	}
}
