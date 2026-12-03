package service

// Discord bug-report: tài khoản Google/Facebook (PasswordHash "$oauth$...") luôn nhận ERR_INVALID_PASSWORD khi xoá tài khoản.
// Nay: tài khoản không có mật khẩu xác nhận bằng OTP gửi email (POST /auth/me/delete-otp), mã dùng một lần, tối đa 5 lần
// sai; tài khoản có mật khẩu vẫn phải dùng mật khẩu (không nhận OTP). /auth/me có has_password.

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type zeroTeacherMoney struct{}

func (zeroTeacherMoney) GetTeacherEarnings(uuid.UUID) (*repository.TeacherEarningsRow, error) {
	return &repository.TeacherEarningsRow{}, nil
}
func (zeroTeacherMoney) GetTeacherPayoutSums(uuid.UUID) (repository.TeacherPayoutSums, error) {
	return repository.TeacherPayoutSums{}, nil
}

func newOAuthDeleteService(t *testing.T) (*AuthService, *deleteAccountFakeUserRepo) {
	t.Helper()
	svc, repo := newDeleteAccountService(t, "Demo@123")
	repo.user.PasswordHash = "$oauth$no-password"
	svc.SetTeacherMoneyReader(zeroTeacherMoney{})
	return svc, repo
}

// seedDeleteOTP đặt sẵn OTP đã biết (OTP thật chỉ đi qua email).
func seedDeleteOTP(t *testing.T, svc *AuthService, user *model.User, otp string) {
	t.Helper()
	email := utils.NormalizeEmail(user.Email)
	raw, _ := json.Marshal(accountDeleteOTP{OTPHash: utils.HashOTP(otp, email), Email: email})
	if err := svc.redisClient.Set(context.Background(), constants.KeyAccountDeleteOTP(user.ID.String()), raw, otpTTL).Err(); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteAccount_OAuth_XacNhanBangOTP(t *testing.T) {
	ctx := context.Background()
	svc, repo := newOAuthDeleteService(t)
	uid := repo.user.ID

	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{Password: "bat-ky"}); !errors.Is(err, ErrDeleteOTPRequired) {
		t.Fatalf("OAuth gửi mật khẩu: err=%v, muốn ERR_OTP_REQUIRED", err)
	}
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "123456"}); !errors.Is(err, ErrDeleteOTPExpired) {
		t.Fatalf("chưa xin mã: err=%v, muốn ERR_OTP_EXPIRED", err)
	}

	if err := svc.RequestAccountDeleteOTP(ctx, uid); err != nil {
		t.Fatalf("xin OTP: %v", err)
	}
	if n, _ := svc.redisClient.Exists(ctx, constants.KeyAccountDeleteOTP(uid.String())).Result(); n != 1 {
		t.Fatal("xin OTP phải lưu mã vào Redis")
	}

	seedDeleteOTP(t, svc, repo.user, "654321")
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "000000"}); !errors.Is(err, ErrDeleteOTPInvalid) {
		t.Fatalf("sai mã: err=%v, muốn ERR_INVALID_OTP", err)
	}
	if repo.saved != nil {
		t.Fatal("sai mã không được xoá tài khoản")
	}
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "654321"}); err != nil {
		t.Fatalf("đúng mã: %v", err)
	}
	if repo.saved == nil || repo.saved.IsActive || repo.saved.SelfDeletedAt == nil {
		t.Fatalf("đúng mã phải xoá (is_active=false, self_deleted_at): %+v", repo.saved)
	}
	// Mã dùng một lần.
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "654321"}); !errors.Is(err, ErrDeleteOTPExpired) {
		t.Fatalf("dùng lại mã: err=%v, muốn ERR_OTP_EXPIRED", err)
	}
}

func TestDeleteAccount_OAuth_SaiQuaNhieuLanThiHuyMa(t *testing.T) {
	ctx := context.Background()
	svc, repo := newOAuthDeleteService(t)
	uid := repo.user.ID
	seedDeleteOTP(t, svc, repo.user, "111111")
	for i := 1; i < int(accountDeleteOTPMaxAttempts); i++ {
		if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "999999"}); !errors.Is(err, ErrDeleteOTPInvalid) {
			t.Fatalf("lần sai %d: err=%v", i, err)
		}
	}
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "999999"}); !errors.Is(err, ErrDeleteOTPTooManyTries) {
		t.Fatalf("lần sai thứ 5: err=%v, muốn ERR_OTP_TOO_MANY_ATTEMPTS", err)
	}
	// Mã đã bị huỷ: nhập đúng cũng không xoá được.
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "111111"}); !errors.Is(err, ErrDeleteOTPExpired) {
		t.Fatalf("mã đã huỷ: err=%v, muốn ERR_OTP_EXPIRED", err)
	}
	if repo.saved != nil {
		t.Fatal("không được xoá tài khoản")
	}
}

func TestDeleteAccount_CoMatKhau_KhongNhanOTP(t *testing.T) {
	ctx := context.Background()
	svc, repo := newDeleteAccountService(t, "Demo@123")
	uid := repo.user.ID
	if err := svc.RequestAccountDeleteOTP(ctx, uid); !errors.Is(err, ErrDeleteOTPNotApplicable) {
		t.Fatalf("tài khoản có mật khẩu xin OTP: err=%v, muốn ERR_HAS_PASSWORD", err)
	}
	seedDeleteOTP(t, svc, repo.user, "222222")
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "222222"}); !errors.Is(err, ErrDeletePasswordRequired) {
		t.Fatalf("tài khoản có mật khẩu dùng OTP: err=%v, muốn ERR_PASSWORD_REQUIRED", err)
	}
	if repo.saved != nil {
		t.Fatal("không được xoá tài khoản")
	}
}

func TestUserResponse_HasPassword(t *testing.T) {
	hash, _ := utils.HashPassword("Demo@123")
	for _, c := range []struct {
		hash string
		want bool
	}{{hash, true}, {"$oauth$no-password", false}, {"", false}} {
		got := userResponseFromModel(&model.User{PasswordHash: c.hash}).HasPassword
		if got == nil || *got != c.want {
			t.Fatalf("hash %q: has_password=%v, muốn %v", c.hash, got, c.want)
		}
	}
}

// Thử song song: tổng số lần thử vẫn không vượt 5 (lượt giữ bằng INCR trước khi so mã), nên sau loạt đoán sai đồng thời
// mã đã bị huỷ và nhập đúng cũng không xoá được.
func TestDeleteAccount_OAuth_DoanSongSongKhongVuotGioiHan(t *testing.T) {
	ctx := context.Background()
	svc, repo := newOAuthDeleteService(t)
	uid := repo.user.ID
	seedDeleteOTP(t, svc, repo.user, "333333")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _ = svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "999999"}) }()
	}
	wg.Wait()
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "333333"}); err == nil {
		t.Fatal("sau 20 lần đoán song song, mã đúng vẫn dùng được: giới hạn 5 lần bị vượt")
	}
}

type richTeacherMoney struct{ zeroTeacherMoney }

func (richTeacherMoney) GetTeacherEarnings(uuid.UUID) (*repository.TeacherEarningsRow, error) {
	return &repository.TeacherEarningsRow{TotalEarnings: decimal.NewFromInt(100)}, nil
}

// Ví còn tiền chặn xoá: mã chưa bị tiêu, rút hết tiền rồi dùng lại đúng mã đó được.
func TestDeleteAccount_OAuth_ViConTienThiGiuMa(t *testing.T) {
	ctx := context.Background()
	svc, repo := newOAuthDeleteService(t)
	uid := repo.user.ID
	seedDeleteOTP(t, svc, repo.user, "444444")
	svc.SetTeacherMoneyReader(richTeacherMoney{})
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "444444"}); !errors.Is(err, ErrAccountHasBalance) {
		t.Fatalf("ví còn tiền: err=%v, muốn ErrAccountHasBalance", err)
	}
	svc.SetTeacherMoneyReader(zeroTeacherMoney{})
	if err := svc.DeleteAccount(ctx, uid, dto.DeleteAccountDto{OTP: "444444"}); err != nil {
		t.Fatalf("dùng lại mã sau khi ví hết tiền: %v", err)
	}
}
