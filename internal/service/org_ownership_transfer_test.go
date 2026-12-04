package service

// GD0 B0d (không cần DB): chuyển quyền sở hữu tổ chức qua OTP. Redis thật bằng miniredis, kho vai tổ chức giả.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type fakeOwnershipStore struct {
	mu        sync.Mutex
	owners    map[uuid.UUID]bool
	targets   map[uuid.UUID]repository.OwnershipTransferTarget
	err       error
	calls     atomic.Int32
	lastKeep  bool
	lastFrom  uuid.UUID
	lastTo    uuid.UUID
	transfers chan struct{}
	// missingRoles: vai mặc định coi như không có.
	missingRoles map[string]bool
}

func (f *fakeOwnershipStore) IsActiveOrgOwner(_ context.Context, _, userID uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owners[userID], nil
}

func (f *fakeOwnershipStore) ActiveOrgOwnerIDs(_ context.Context, _ uuid.UUID) ([]uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []uuid.UUID
	for id, ok := range f.owners {
		if ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (f *fakeOwnershipStore) OrgDefaultRoleExists(_ context.Context, _ uuid.UUID, name string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.missingRoles[name], nil
}

func (f *fakeOwnershipStore) OwnershipTransferTargetStatus(_ context.Context, _, userID uuid.UUID) (repository.OwnershipTransferTarget, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.targets[userID], nil
}

func (f *fakeOwnershipStore) TransferOrgOwnership(_ context.Context, _, from, to uuid.UUID, keepAsAdmin bool) error {
	f.calls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastFrom, f.lastTo, f.lastKeep = from, to, keepAsAdmin
	return f.err
}

type fakeOrgReader struct {
	orgs map[uuid.UUID]*model.Organization
}

func (f fakeOrgReader) GetOrganizationByID(_ context.Context, id uuid.UUID) (*model.Organization, error) {
	return f.orgs[id], nil
}

type fakeUserReader struct{ users map[uuid.UUID]*model.User }

func (f fakeUserReader) FindUserByID(_ context.Context, id uuid.UUID) (*model.User, error) {
	return f.users[id], nil
}

type fakeFeeLock struct{ locked atomic.Bool }

func (f *fakeFeeLock) OwnerLocked(_ context.Context, ownerType string, _ uuid.UUID) (bool, *time.Time) {
	return ownerType == model.PlatformFeeTargetOrg && f.locked.Load(), nil
}

type fakeRoleChanged struct {
	mu  sync.Mutex
	ids []uuid.UUID
}

func (f *fakeRoleChanged) MarkRoleChanged(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = append(f.ids, id)
	return nil
}

type transferFixture struct {
	t                         *testing.T
	mr                        *miniredis.Miniredis
	rdb                       *redis.Client
	svc                       *OrgOwnershipTransferService
	store                     *fakeOwnershipStore
	fee                       *fakeFeeLock
	marks                     *fakeRoleChanged
	org                       *model.Organization
	owner, target, other, adm uuid.UUID
	otps                      chan string
	notices                   chan OwnershipTransferNotice
}

// transferTestPassword: mật khẩu của chủ tổ chức trong fixture (hash bcrypt MinCost cho nhanh).
const transferTestPassword = "Demo@123"

func newTransferFixture(t *testing.T) *transferFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	f := &transferFixture{t: t, mr: mr, rdb: rdb, owner: uuid.New(), target: uuid.New(), other: uuid.New(), adm: uuid.New(),
		fee: &fakeFeeLock{}, marks: &fakeRoleChanged{}, otps: make(chan string, 16), notices: make(chan OwnershipTransferNotice, 32)}
	f.org = &model.Organization{Name: "Trung tâm <b>A</b>", Status: model.OrganizationStatusActive}
	f.org.ID = uuid.New()
	f.store = &fakeOwnershipStore{
		owners: map[uuid.UUID]bool{f.owner: true},
		targets: map[uuid.UUID]repository.OwnershipTransferTarget{
			f.target: {Active: true, Verified: true, Member: true},
			f.other:  {Active: true, Verified: true, Member: true},
			f.adm:    {Active: true, Verified: true, Member: true},
		},
	}
	ownerHash, err := bcrypt.GenerateFromPassword([]byte(transferTestPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	users := map[uuid.UUID]*model.User{}
	for name, id := range map[string]uuid.UUID{"owner": f.owner, "target": f.target, "other": f.other, "adm": f.adm} {
		u := &model.User{Email: strings.ToUpper(name) + "@40study.test", UserName: name, IsActive: true, IsVerified: true}
		u.ID = id
		if id == f.owner {
			u.PasswordHash = string(ownerHash)
		}
		users[id] = u
	}
	f.svc = NewOrgOwnershipTransferService(f.store, fakeOrgReader{orgs: map[uuid.UUID]*model.Organization{f.org.ID: f.org}},
		fakeUserReader{users: users}, rdb, f.fee, f.marks, nil)
	f.svc.SetOTPSender(func(_ uuid.UUID, to, orgName, fromName, otp string) error {
		if to != "target@40study.test" && to != "other@40study.test" {
			t.Errorf("OTP gửi sai địa chỉ %q", to)
		}
		f.otps <- otp
		return nil
	})
	f.svc.SetNoticeSender(func(n OwnershipTransferNotice) error { f.notices <- n; return nil })
	return f
}

// drainNotices: các email báo đã gửi (đợi tối đa want email).
func (f *transferFixture) drainNotices(want int) []OwnershipTransferNotice {
	f.t.Helper()
	var out []OwnershipTransferNotice
	deadline := time.After(2 * time.Second)
	for len(out) < want {
		select {
		case n := <-f.notices:
			out = append(out, n)
		case <-deadline:
			return out
		}
	}
	// Không còn email thừa.
	select {
	case n := <-f.notices:
		out = append(out, n)
	case <-time.After(100 * time.Millisecond):
	}
	return out
}

func (f *transferFixture) request(to uuid.UUID, keepAs string) string {
	f.t.Helper()
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.owner, to, keepAs, transferTestPassword, ""); err != nil {
		f.t.Fatalf("Request: %v", err)
	}
	select {
	case otp := <-f.otps:
		return otp
	case <-time.After(2 * time.Second):
		f.t.Fatal("không gửi OTP")
		return ""
	}
}

func wrongOTP(otp string) string {
	if otp == "000000" {
		return "111111"
	}
	return "000000"
}

func TestOwnershipTransfer_ThanhCong_HaiCachGiuVai(t *testing.T) {
	for _, keep := range []string{dto.OwnershipKeepAsAdmin, dto.OwnershipKeepAsNone} {
		f := newTransferFixture(t)
		ctx := context.Background()
		otp := f.request(f.target, keep)

		raw, err := f.rdb.Get(ctx, constants.KeyOrgOwnerTransfer(f.org.ID.String())).Result()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(raw, otp) || !strings.Contains(raw, `"otp_hash"`) {
			t.Fatalf("Redis phải chỉ lưu hash của OTP: %s", raw)
		}
		if ttl := f.mr.TTL(constants.KeyOrgOwnerTransfer(f.org.ID.String())); ttl <= 14*time.Minute || ttl > 15*time.Minute {
			t.Errorf("TTL = %v, muốn 15 phút", ttl)
		}
		// Chủ và người nhận xem được yêu cầu; người khác thì không.
		if got, err := f.svc.Get(ctx, f.org.ID, f.target); err != nil || got.To.ID != f.target.String() || got.KeepAs != keep {
			t.Fatalf("người nhận xem yêu cầu: %+v %v", got, err)
		}
		if _, err := f.svc.Get(ctx, f.org.ID, f.other); !errors.Is(err, ErrOwnershipTransferNotFound) {
			t.Fatalf("người ngoài yêu cầu xem: err = %v", err)
		}

		out, err := f.svc.Accept(ctx, f.org.ID, f.target, otp)
		if err != nil {
			t.Fatalf("keep_as=%s: Accept: %v", keep, err)
		}
		if out.From.ID != f.owner.String() || out.To.ID != f.target.String() {
			t.Errorf("kết quả: %+v", out)
		}
		if f.store.calls.Load() != 1 || f.store.lastFrom != f.owner || f.store.lastTo != f.target || f.store.lastKeep != (keep == dto.OwnershipKeepAsAdmin) {
			t.Errorf("keep_as=%s: chuyển gọi %d lần from=%s to=%s keep=%v", keep, f.store.calls.Load(), f.store.lastFrom, f.store.lastTo, f.store.lastKeep)
		}
		if len(f.marks.ids) != 2 {
			t.Errorf("phải làm mới phiên của cả hai người: %v", f.marks.ids)
		}
		if f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || f.mr.Exists(constants.KeyOrgOwnerTransferFails(f.org.ID.String())) {
			t.Error("mã phải bị dùng (xoá) sau khi chuyển")
		}
		if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
			t.Errorf("dùng lại mã: err = %v", err)
		}
	}
}

func TestOwnershipTransfer_SaiMa5LanKhoa(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	bad := wrongOTP(otp)
	for i := 1; i <= 4; i++ {
		if _, err := f.svc.Accept(ctx, f.org.ID, f.target, bad); !errors.Is(err, ErrDeleteOTPInvalid) {
			t.Fatalf("lần sai %d: err = %v, muốn ERR_INVALID_OTP", i, err)
		}
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, bad); !errors.Is(err, ErrDeleteOTPTooManyTries) {
		t.Fatalf("lần sai 5: err = %v, muốn ERR_OTP_TOO_MANY_ATTEMPTS", err)
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("sau khi khoá, mã đúng vẫn không dùng được: err = %v", err)
	}
	if f.store.calls.Load() != 0 {
		t.Fatal("không được chuyển khi đã khoá")
	}
}

func TestOwnershipTransfer_HetHan(t *testing.T) {
	f := newTransferFixture(t)
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	f.mr.FastForward(15*time.Minute + time.Second)
	if _, err := f.svc.Accept(context.Background(), f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("hết hạn: err = %v, muốn TRANSFER_NOT_FOUND", err)
	}
}

func TestOwnershipTransfer_YeuCauMoiGhiDe(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	first := f.request(f.target, dto.OwnershipKeepAsNone)
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, wrongOTP(first)); !errors.Is(err, ErrDeleteOTPInvalid) {
		t.Fatal(err)
	}
	second := f.request(f.other, dto.OwnershipKeepAsAdmin)
	if f.mr.Exists(constants.KeyOrgOwnerTransferFails(f.org.ID.String())) {
		t.Error("yêu cầu mới phải đặt lại số lần sai")
	}
	// Người nhận cũ không còn yêu cầu nào.
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, first); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("người nhận của yêu cầu cũ: err = %v", err)
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.other, second); err != nil {
		t.Fatalf("yêu cầu mới: %v", err)
	}
	if f.store.lastTo != f.other || !f.store.lastKeep {
		t.Errorf("phải chuyển theo yêu cầu mới: to=%s keep=%v", f.store.lastTo, f.store.lastKeep)
	}
}

func TestOwnershipTransfer_Huy(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	if _, _, err := f.svc.Cancel(ctx, f.org.ID, f.owner); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("huỷ khi không có yêu cầu: err = %v", err)
	}
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	if _, _, err := f.svc.Cancel(ctx, f.org.ID, f.adm); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("không phải chủ huỷ: err = %v", err)
	}
	out, declined, err := f.svc.Cancel(ctx, f.org.ID, f.owner)
	if err != nil || declined || out.To.ID != f.target.String() {
		t.Fatalf("chủ huỷ: %+v declined=%v %v", out, declined, err)
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("nhận sau khi huỷ: err = %v", err)
	}
}

func TestOwnershipTransfer_NguoiNhanKhongHopLe(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	notMember, unverified, inactive, coOwner := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.store.targets[notMember] = repository.OwnershipTransferTarget{Active: true, Verified: true}
	f.store.targets[unverified] = repository.OwnershipTransferTarget{Active: true, Member: true}
	f.store.targets[inactive] = repository.OwnershipTransferTarget{Verified: true, Member: true}
	f.store.targets[coOwner] = repository.OwnershipTransferTarget{Active: true, Verified: true, Member: true, Owner: true}
	cases := []struct {
		name string
		to   uuid.UUID
		want error
	}{
		{"không là thành viên", notMember, ErrOwnershipTransferTargetNotMember},
		{"không tồn tại", uuid.New(), ErrOwnershipTransferTargetNotMember},
		{"bị khoá", inactive, ErrOwnershipTransferTargetNotMember},
		{"chưa xác minh", unverified, ErrOwnershipTransferTargetUnverified},
		{"chính mình", f.owner, ErrOwnershipTransferSelf},
		{"đã là chủ", coOwner, ErrOwnershipTransferTargetAlreadyOwner},
	}
	for _, c := range cases {
		if _, err := f.svc.Request(ctx, f.org.ID, f.owner, c.to, dto.OwnershipKeepAsNone, transferTestPassword, ""); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, muốn %v", c.name, err, c.want)
		}
	}
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, "ADMIN", transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferInvalidKeepAs) {
		t.Errorf("keep_as sai: err = %v", err)
	}
	if f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || len(f.otps) != 0 {
		t.Error("yêu cầu không hợp lệ không được tạo key hay gửi mã")
	}
}

func TestOwnershipTransfer_KhongPhaiChu_403(t *testing.T) {
	f := newTransferFixture(t)
	// ORG_ADMIN (hay quản trị hệ thống) có đủ quyền tổ chức nhưng không phải chủ theo tên vai.
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.adm, f.target, dto.OwnershipKeepAsNone, transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("ORG_ADMIN tạo yêu cầu: err = %v, muốn ORG_OWNER_ONLY", err)
	}
	if got := ErrOwnershipTransferOwnerOnly.Status; got != 403 {
		t.Errorf("status = %d", got)
	}
}

func TestOwnershipTransfer_ToChucKhongHoatDong(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	// Review L4: kiểm chủ trước, nên tổ chức không tồn tại (không ai là chủ) cũng là 403 như mọi người không phải chủ.
	f.store.owners = map[uuid.UUID]bool{f.owner: true}
	if _, err := f.svc.Request(ctx, uuid.New(), f.adm, f.target, dto.OwnershipKeepAsNone, transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Errorf("tổ chức không tồn tại, người không phải chủ: err = %v", err)
	}
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	f.org.Status = "suspended"
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferOrgInactive) {
		t.Errorf("tổ chức tạm dừng: err = %v", err)
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferOrgInactive) {
		t.Errorf("nhận khi tổ chức tạm dừng: err = %v", err)
	}
}

func TestOwnershipTransfer_HetHanPhiSan_403(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	f.fee.locked.Store(true)
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferFeeLocked) {
		t.Fatalf("tạo yêu cầu khi hết hạn phí: err = %v", err)
	}
	if ErrOwnershipTransferFeeLocked.Code != "PLATFORM_FEE_EXPIRED" || ErrOwnershipTransferFeeLocked.Status != 403 {
		t.Errorf("mã lỗi khoá phí: %+v", ErrOwnershipTransferFeeLocked)
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferFeeLocked) {
		t.Fatalf("nhận khi hết hạn phí: err = %v", err)
	}
	if f.mr.Exists(constants.KeyOrgOwnerTransferFails(f.org.ID.String())) {
		t.Error("bị chặn vì phí sàn không được tiêu lượt nhập mã")
	}
	f.fee.locked.Store(false)
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); err != nil {
		t.Fatalf("đã đóng phí: %v", err)
	}
}

func TestOwnershipTransfer_NguoiKhacNhapMa_KhongTieuLuot(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	for i := 0; i < 10; i++ {
		if _, err := f.svc.Accept(ctx, f.org.ID, f.other, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
			t.Fatalf("người khác nhận: err = %v", err)
		}
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); err != nil {
		t.Fatalf("người nhận thật vẫn nhận được: %v", err)
	}
}

func TestOwnershipTransfer_HaiLanNhanDongThoi_MotLanChuyen(t *testing.T) {
	f := newTransferFixture(t)
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	var ok atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	// 5 lượt song song = đúng hạn mức lượt thử, nên mọi lượt đều được so mã; chỉ một lượt được dùng mã.
	for i := 0; i < orgOwnerTransferMaxAttempts; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := f.svc.Accept(context.Background(), f.org.ID, f.target, otp); err == nil {
				ok.Add(1)
			} else if !errors.Is(err, ErrOwnershipTransferNotFound) {
				t.Errorf("nhận song song: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if ok.Load() != 1 || f.store.calls.Load() != 1 {
		t.Fatalf("thành công %d lần, chuyển %d lần, muốn 1/1", ok.Load(), f.store.calls.Load())
	}
}

func TestOwnershipTransfer_LoiKhiChuyen(t *testing.T) {
	for _, c := range []struct {
		repoErr error
		want    error
	}{
		{repository.ErrOwnershipTransferStale, ErrOwnershipTransferStale},
		{repository.ErrLastOrgOwner, ErrLastOrgOwner},
	} {
		f := newTransferFixture(t)
		otp := f.request(f.target, dto.OwnershipKeepAsNone)
		f.store.err = c.repoErr
		if _, err := f.svc.Accept(context.Background(), f.org.ID, f.target, otp); !errors.Is(err, c.want) {
			t.Errorf("repo %v: err = %v, muốn %v", c.repoErr, err, c.want)
		}
		if len(f.marks.ids) != 0 {
			t.Error("chuyển lỗi không được làm mới phiên")
		}
	}
}

func TestOwnershipTransfer_EmailNguoiNhanDoi_MaHetHieuLuc(t *testing.T) {
	f := newTransferFixture(t)
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	users := f.svc.users.(fakeUserReader).users
	users[f.target].Email = "moi@40study.test"
	if _, err := f.svc.Accept(context.Background(), f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("email đổi: err = %v", err)
	}
}

// Review M2: tài khoản có mật khẩu phải nhập đúng mật khẩu; tài khoản OAuth (chưa có mật khẩu) bỏ qua.
func TestOwnershipTransfer_XacNhanMatKhauNguoiChuyen(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	hash, err := utils.HashPassword("Demo@123")
	if err != nil {
		t.Fatal(err)
	}
	users := f.svc.users.(fakeUserReader).users
	users[f.owner].PasswordHash = hash
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, "", ""); !errors.Is(err, ErrOwnershipTransferPasswordRequired) {
		t.Fatalf("thiếu mật khẩu: err = %v", err)
	}
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, "sai", ""); !errors.Is(err, ErrOwnershipTransferInvalidPassword) ||
		ErrOwnershipTransferInvalidPassword.Code != "ERR_INVALID_PASSWORD" {
		t.Fatalf("sai mật khẩu: err = %v", err)
	}
	if f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || len(f.otps) != 0 || len(f.notices) != 0 {
		t.Fatal("sai mật khẩu không được tạo yêu cầu, gửi mã hay email")
	}
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, "Demo@123", ""); err != nil {
		t.Fatalf("đúng mật khẩu: %v", err)
	}
	// Người không phải chủ: 403 trước bước mật khẩu (không thành chỗ đoán mật khẩu).
	if _, err := f.svc.Request(ctx, f.org.ID, f.adm, f.target, dto.OwnershipKeepAsNone, "", ""); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("không phải chủ: err = %v", err)
	}
	users[f.owner].PasswordHash = "$oauth$no-password"
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, "", ""); !errors.Is(err, ErrOwnershipTransferInitiatorOTPSent) {
		t.Fatalf("tài khoản OAuth không nhập mật khẩu mà phải qua OTP người chuyển: %v", err)
	}
}

// Review M2: người chuyển và các chủ khác nhận email báo khi có yêu cầu và khi đã chuyển; người nhận không nhận email báo;
// email báo không chứa OTP.
func TestOwnershipTransfer_EmailBaoChoCacChu(t *testing.T) {
	f := newTransferFixture(t)
	coOwner := uuid.New()
	f.store.owners[coOwner] = true
	u := &model.User{Email: "CO@40study.test", UserName: "co", IsActive: true}
	u.ID = coOwner
	f.svc.users.(fakeUserReader).users[coOwner] = u

	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	got := f.drainNotices(2)
	if len(got) != 2 {
		t.Fatalf("email báo khi có yêu cầu: %d, muốn 2 (người chuyển + chủ khác): %+v", len(got), got)
	}
	to := map[string]bool{}
	for _, n := range got {
		to[n.To] = true
		if n.Accepted || n.ToName != "target" || n.FromName != "owner" || strings.Contains(n.OrgName+n.FromName+n.ToName, otp) {
			t.Errorf("email báo yêu cầu: %+v", n)
		}
	}
	if !to["owner@40study.test"] || !to["co@40study.test"] {
		t.Errorf("người nhận email báo: %v", to)
	}
	if _, err := f.svc.Accept(context.Background(), f.org.ID, f.target, otp); err != nil {
		t.Fatal(err)
	}
	got = f.drainNotices(2)
	if len(got) != 2 {
		t.Fatalf("email báo đã chuyển: %d, muốn 2: %+v", len(got), got)
	}
	for _, n := range got {
		if !n.Accepted || n.To == "target@40study.test" {
			t.Errorf("email báo đã chuyển: %+v", n)
		}
	}
}

// Review L5: thiếu vai mặc định cần cho bước chuyển: chặn ngay khi tạo yêu cầu.
func TestOwnershipTransfer_ThieuVaiMacDinh(t *testing.T) {
	f := newTransferFixture(t)
	f.store.missingRoles = map[string]bool{repository.OrgAdminRoleName: true}
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.owner, f.target, dto.OwnershipKeepAsAdmin, transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferRoleMissing) {
		t.Fatalf("thiếu ORG_ADMIN, keep_as=ORG_ADMIN: err = %v", err)
	}
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, transferTestPassword, ""); err != nil {
		t.Fatalf("thiếu ORG_ADMIN, keep_as=none vẫn được: %v", err)
	}
	f.store.missingRoles = map[string]bool{repository.OrgOwnerRoleName: true}
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone, transferTestPassword, ""); !errors.Is(err, ErrOwnershipTransferRoleMissing) {
		t.Fatalf("thiếu ORG_OWNER: err = %v", err)
	}
}

// Review L8: người nhận từ chối bằng DELETE; người không phải chủ cũng không phải người nhận: 403.
func TestOwnershipTransfer_NguoiNhanTuChoi(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	if _, _, err := f.svc.Cancel(ctx, f.org.ID, f.other); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("người ngoài huỷ: err = %v", err)
	}
	out, declined, err := f.svc.Cancel(ctx, f.org.ID, f.target)
	if err != nil || !declined || out.To.ID != f.target.String() {
		t.Fatalf("người nhận từ chối: %+v declined=%v %v", out, declined, err)
	}
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, otp); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("nhận sau khi từ chối: err = %v", err)
	}
	if _, _, err := f.svc.Cancel(ctx, f.org.ID, f.target); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("hết yêu cầu, người nhận cũ huỷ: err = %v (không phải chủ)", err)
	}
}

// Review L1/L2/L3: xoá chỉ khi yêu cầu còn đúng bản đã đọc (bản mới ghi đè thì giữ nguyên cả bộ đếm của nó); bộ đếm lần sai
// luôn có hạn.
func TestOwnershipTransfer_XoaSoSanhVaBoDemCoHan(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	if _, err := f.svc.Accept(ctx, f.org.ID, f.target, wrongOTP(otp)); !errors.Is(err, ErrDeleteOTPInvalid) {
		t.Fatal(err)
	}
	failsKey := constants.KeyOrgOwnerTransferFails(f.org.ID.String())
	if ttl := f.mr.TTL(failsKey); ttl <= 0 || ttl > 15*time.Minute {
		t.Fatalf("bộ đếm lần sai phải có hạn: ttl = %v", ttl)
	}
	ok, err := f.svc.deleteIfSame(ctx, f.org.ID, `{"cu":true}`)
	if err != nil || ok {
		t.Fatalf("xoá theo bản cũ: ok=%v err=%v, muốn không xoá", ok, err)
	}
	if !f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || !f.mr.Exists(failsKey) {
		t.Fatal("bản đang chờ (và bộ đếm của nó) bị xoá nhầm")
	}
	raw, _ := f.rdb.Get(ctx, constants.KeyOrgOwnerTransfer(f.org.ID.String())).Result()
	if ok, err := f.svc.deleteIfSame(ctx, f.org.ID, raw); err != nil || !ok || f.mr.Exists(failsKey) {
		t.Fatalf("xoá đúng bản: ok=%v err=%v, bộ đếm còn=%v", ok, err, f.mr.Exists(failsKey))
	}
}

// Review verify: người chuyển chưa có mật khẩu (Google/Facebook) xác nhận bằng OTP gửi tới email của mình, như xoá tài khoản.
func TestOwnershipTransfer_OTPNguoiChuyenChuaCoMatKhau(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	users := f.svc.users.(fakeUserReader).users
	users[f.owner].PasswordHash = "$oauth$no-password"
	codes := make(chan string, 8)
	f.svc.SetInitiatorOTPSender(func(to, orgName, toName, otp string) error {
		if to != "owner@40study.test" {
			t.Errorf("OTP người chuyển gửi sai địa chỉ %q", to)
		}
		codes <- otp
		return nil
	})
	next := func() string {
		t.Helper()
		select {
		case c := <-codes:
			return c
		case <-time.After(3 * time.Second):
			t.Fatal("không nhận được OTP người chuyển")
			return ""
		}
	}
	key := constants.KeyOrgOwnerTransferInitiatorOTP(f.org.ID.String(), f.owner.String())
	req := func(to uuid.UUID, otp string) error {
		_, err := f.svc.Request(ctx, f.org.ID, f.owner, to, dto.OwnershipKeepAsNone, "", otp)
		return err
	}
	wrong := func(code string) string {
		if code == "000000" {
			return "111111"
		}
		return "000000"
	}

	// Người nhận không hợp lệ: báo lỗi ngay, không gửi mã.
	f.store.targets[f.other] = repository.OwnershipTransferTarget{Active: true, Verified: false, Member: true}
	if err := req(f.other, ""); !errors.Is(err, ErrOwnershipTransferTargetUnverified) || f.mr.Exists(key) {
		t.Fatalf("người nhận chưa xác minh: err = %v, có mã = %v", err, f.mr.Exists(key))
	}
	f.store.targets[f.other] = repository.OwnershipTransferTarget{Active: true, Verified: true, Member: true}

	if err := req(f.target, "123456"); !errors.Is(err, ErrDeleteOTPExpired) {
		t.Fatalf("chưa lấy mã mà gửi mã: err = %v", err)
	}
	if err := req(f.target, ""); !errors.Is(err, ErrOwnershipTransferInitiatorOTPSent) || ErrOwnershipTransferInitiatorOTPSent.Status != 202 {
		t.Fatalf("lần đầu: err = %v, muốn 202 INITIATOR_OTP_SENT", err)
	}
	code := next()
	if raw, _ := f.mr.Get(key); strings.Contains(raw, code) || f.mr.TTL(key) <= 0 {
		t.Fatal("Redis chỉ được lưu hash của mã, có hạn")
	}
	if f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || len(f.otps) != 0 || len(f.notices) != 0 {
		t.Fatal("lượt lấy mã không được tạo yêu cầu, gửi mã người nhận hay email báo")
	}
	if err := req(f.target, wrong(code)); !errors.Is(err, ErrDeleteOTPInvalid) {
		t.Fatalf("sai mã: err = %v", err)
	}
	// Mã gắn với người nhận đã yêu cầu: đổi người nhận thì mã cũ hết hiệu lực.
	if err := req(f.other, code); !errors.Is(err, ErrDeleteOTPExpired) || f.mr.Exists(key) {
		t.Fatalf("đổi người nhận: err = %v", err)
	}

	if err := req(f.target, ""); !errors.Is(err, ErrOwnershipTransferInitiatorOTPSent) {
		t.Fatal(err)
	}
	code = next()
	if err := req(f.target, code); err != nil {
		t.Fatalf("đúng mã: %v", err)
	}
	if !f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || f.mr.Exists(key) {
		t.Fatal("đúng mã phải tạo yêu cầu và dùng hết mã người chuyển")
	}
	if err := req(f.target, code); !errors.Is(err, ErrDeleteOTPExpired) {
		t.Fatalf("dùng lại mã: err = %v", err)
	}

	// Tối đa 5 lượt mỗi mã; lượt thứ 5 sai thì huỷ mã.
	if err := req(f.target, ""); !errors.Is(err, ErrOwnershipTransferInitiatorOTPSent) {
		t.Fatal(err)
	}
	code = next()
	for i := 1; i <= orgOwnerTransferMaxAttempts; i++ {
		err := req(f.target, wrong(code))
		if i < orgOwnerTransferMaxAttempts && !errors.Is(err, ErrDeleteOTPInvalid) {
			t.Fatalf("lượt %d: err = %v", i, err)
		}
		if i == orgOwnerTransferMaxAttempts && !errors.Is(err, ErrDeleteOTPTooManyTries) {
			t.Fatalf("lượt cuối: err = %v", err)
		}
	}
	if err := req(f.target, code); !errors.Is(err, ErrDeleteOTPExpired) {
		t.Fatalf("mã đã huỷ vẫn dùng được: err = %v", err)
	}
}
