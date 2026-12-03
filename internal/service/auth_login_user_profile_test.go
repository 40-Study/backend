package service

// User trong response đăng nhập phải có full_name và avatar_url như GET /auth/me. Trước đây completeLogin (chọn
// hồ sơ/tổ chức, đổi hồ sơ/tổ chức, đăng nhập vai trò hệ thống không có tổ chức) và nhánh "chưa có vai trò" của
// Login/OAuth tự dựng user và bỏ sót full_name (nhánh "chưa có vai trò" bỏ cả avatar_url), nên app hiện username
// hoặc "User" tới khi gọi /auth/me. Test chạy AuthService thật với miniredis; repo user là fake.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

func profileTestUser(t *testing.T, password string) *model.User {
	t.Helper()
	hash, err := utils.HashPassword(password)
	if err != nil {
		t.Fatalf("hash mật khẩu: %v", err)
	}
	fullName, avatar := "Nguyễn Văn A", "https://cdn.example.com/a.png"
	return &model.User{
		BaseModel:    model.BaseModel{ID: uuid.New(), CreatedAt: time.Now()},
		Email:        "profile-login@40study.test",
		UserName:     "profile-login",
		FullName:     &fullName,
		AvatarURL:    &avatar,
		PasswordHash: hash,
		IsActive:     true,
	}
}

func newProfileTestService(t *testing.T, user *model.User) *AuthService {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	cfg := &config.Config{
		JWTSecret:            "test-secret-for-login-profile",
		JWTAccessExpiration:  15 * time.Minute,
		JWTRefreshExpiration: time.Hour,
	}
	usr := &lastLoginFakeUserSystemRoleRepo{}
	return NewAuthService(cfg, &lastLoginFakeUserRepo{user: user}, nil, nil, usr, nil, usr, rdb)
}

// assertUserHasProfile kiểm cả struct lẫn JSON thật client nhận.
func assertUserHasProfile(t *testing.T, path string, got *dto.UserResponseDto, user *model.User) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: response không có user", path)
	}
	raw, _ := json.Marshal(got)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if m["full_name"] != *user.FullName {
		t.Errorf("%s: full_name = %v, muốn %q (json: %s)", path, m["full_name"], *user.FullName, raw)
	}
	if m["avatar_url"] != *user.AvatarURL {
		t.Errorf("%s: avatar_url = %v, muốn %q (json: %s)", path, m["avatar_url"], *user.AvatarURL, raw)
	}
}

func TestCompleteLogin_UserCoFullNameVaAvatar(t *testing.T) {
	user := profileTestUser(t, "Demo@123")
	svc := newProfileTestService(t, user)
	device := dto.DeviceInfoDTO{DeviceID: uuid.NewString(), DeviceName: "Pixel"}

	legacy, err := svc.completeLogin(context.Background(), user, device, dto.SystemRoleDto{ID: uuid.NewString(), Name: "TEACHER"}, nil)
	if err != nil {
		t.Fatalf("completeLogin: %v", err)
	}
	assertUserHasProfile(t, "completeLogin (select/switch profile/org)", &legacy.User, user)

	unified, err := svc.completeLoginUnified(context.Background(), user, device, dto.UnifiedRoleDto{ID: uuid.NewString(), Type: "system", RoleName: "TEACHER"})
	if err != nil {
		t.Fatalf("completeLoginUnified: %v", err)
	}
	assertUserHasProfile(t, "completeLoginUnified (login 1 vai trò, select/switch role, OAuth)", &unified.User, user)
}

func TestLogin_ChuaCoVaiTro_UserCoFullNameVaAvatar(t *testing.T) {
	user := profileTestUser(t, "Demo@123")
	svc := newProfileTestService(t, user)

	resp, err := svc.Login(context.Background(), dto.LoginRequestDto{
		Email: user.Email, Password: "Demo@123",
		DeviceInfo: dto.DeviceInfoDTO{DeviceID: uuid.NewString()},
	})
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if !resp.NeedsRoleRegistration {
		t.Fatalf("tiền điều kiện: muốn nhánh chưa có vai trò, nhận %+v", resp)
	}
	assertUserHasProfile(t, "Login chưa có vai trò", resp.User, user)
}
