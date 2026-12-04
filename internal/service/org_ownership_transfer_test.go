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
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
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
}

func (f *fakeOwnershipStore) IsActiveOrgOwner(_ context.Context, _, userID uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.owners[userID], nil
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
}

func newTransferFixture(t *testing.T) *transferFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	f := &transferFixture{t: t, mr: mr, rdb: rdb, owner: uuid.New(), target: uuid.New(), other: uuid.New(), adm: uuid.New(),
		fee: &fakeFeeLock{}, marks: &fakeRoleChanged{}, otps: make(chan string, 16)}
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
	users := map[uuid.UUID]*model.User{}
	for name, id := range map[string]uuid.UUID{"owner": f.owner, "target": f.target, "other": f.other, "adm": f.adm} {
		u := &model.User{Email: strings.ToUpper(name) + "@40study.test", UserName: name, IsActive: true, IsVerified: true}
		u.ID = id
		users[id] = u
	}
	f.svc = NewOrgOwnershipTransferService(f.store, fakeOrgReader{orgs: map[uuid.UUID]*model.Organization{f.org.ID: f.org}},
		fakeUserReader{users: users}, rdb, f.fee, f.marks, nil)
	f.svc.SetOTPSender(func(to, orgName, fromName, otp string) error {
		if to != "target@40study.test" && to != "other@40study.test" {
			t.Errorf("OTP gửi sai địa chỉ %q", to)
		}
		f.otps <- otp
		return nil
	})
	return f
}

func (f *transferFixture) request(to uuid.UUID, keepAs string) string {
	f.t.Helper()
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.owner, to, keepAs); err != nil {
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
	if _, err := f.svc.Cancel(ctx, f.org.ID, f.owner); !errors.Is(err, ErrOwnershipTransferNotFound) {
		t.Fatalf("huỷ khi không có yêu cầu: err = %v", err)
	}
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	if _, err := f.svc.Cancel(ctx, f.org.ID, f.adm); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("không phải chủ huỷ: err = %v", err)
	}
	if _, err := f.svc.Cancel(ctx, f.org.ID, f.target); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("người nhận huỷ: err = %v", err)
	}
	out, err := f.svc.Cancel(ctx, f.org.ID, f.owner)
	if err != nil || out.To.ID != f.target.String() {
		t.Fatalf("chủ huỷ: %+v %v", out, err)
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
		if _, err := f.svc.Request(ctx, f.org.ID, f.owner, c.to, dto.OwnershipKeepAsNone); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, muốn %v", c.name, err, c.want)
		}
	}
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, "ADMIN"); !errors.Is(err, ErrOwnershipTransferInvalidKeepAs) {
		t.Errorf("keep_as sai: err = %v", err)
	}
	if f.mr.Exists(constants.KeyOrgOwnerTransfer(f.org.ID.String())) || len(f.otps) != 0 {
		t.Error("yêu cầu không hợp lệ không được tạo key hay gửi mã")
	}
}

func TestOwnershipTransfer_KhongPhaiChu_403(t *testing.T) {
	f := newTransferFixture(t)
	// ORG_ADMIN (hay quản trị hệ thống) có đủ quyền tổ chức nhưng không phải chủ theo tên vai.
	if _, err := f.svc.Request(context.Background(), f.org.ID, f.adm, f.target, dto.OwnershipKeepAsNone); !errors.Is(err, ErrOwnershipTransferOwnerOnly) {
		t.Fatalf("ORG_ADMIN tạo yêu cầu: err = %v, muốn ORG_OWNER_ONLY", err)
	}
	if got := ErrOwnershipTransferOwnerOnly.Status; got != 403 {
		t.Errorf("status = %d", got)
	}
}

func TestOwnershipTransfer_ToChucKhongHoatDong(t *testing.T) {
	f := newTransferFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Request(ctx, uuid.New(), f.owner, f.target, dto.OwnershipKeepAsNone); !errors.Is(err, ErrOwnershipTransferOrgNotFound) {
		t.Errorf("tổ chức không tồn tại: err = %v", err)
	}
	otp := f.request(f.target, dto.OwnershipKeepAsNone)
	f.org.Status = "suspended"
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone); !errors.Is(err, ErrOwnershipTransferOrgInactive) {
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
	if _, err := f.svc.Request(ctx, f.org.ID, f.owner, f.target, dto.OwnershipKeepAsNone); !errors.Is(err, ErrOwnershipTransferFeeLocked) {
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
