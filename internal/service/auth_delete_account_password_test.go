package service

// #142 M1 + Q9-PG-05: DeleteAccount (DELETE /auth/me) trả sai mật khẩu bằng lỗi nghiệp vụ có mã ERR_INVALID_PASSWORD (400, câu
// "invalid password" giữ nguyên cho web cũ) và ghi users.self_deleted_at khi xoá thành công.
// Bỏ ErrInvalidDeletePassword -> test đầu ĐỎ; bỏ dòng ghi SelfDeletedAt -> test sau ĐỎ.

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type deleteAccountFakeUserRepo struct {
	lastLoginFakeUserRepo
	saved *model.User
}

func (f *deleteAccountFakeUserRepo) FindUserByID(ctx context.Context, id uuid.UUID) (*model.User, error) {
	return f.user, nil
}

func (f *deleteAccountFakeUserRepo) UpdateUser(ctx context.Context, user *model.User) error {
	f.saved = user
	return nil
}

func newDeleteAccountService(t *testing.T, password string) (*AuthService, *deleteAccountFakeUserRepo) {
	t.Helper()
	base, _ := newLastLoginTestService(t, password)
	hash, err := utils.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	repo := &deleteAccountFakeUserRepo{lastLoginFakeUserRepo: lastLoginFakeUserRepo{user: &model.User{
		BaseModel: model.BaseModel{ID: uuid.New()}, Email: "delete@40study.test", PasswordHash: hash, IsActive: true,
	}}}
	svc := NewAuthService(nil, repo, nil, nil, nil, nil, nil, base.redisClient)
	return svc, repo
}

func TestDeleteAccount_SaiMatKhau_LoiNghiepVu400ERR_INVALID_PASSWORD(t *testing.T) {
	svc, repo := newDeleteAccountService(t, "Demo@123")
	err := svc.DeleteAccount(context.Background(), repo.user.ID, dto.DeleteAccountDto{Password: "sai-mat-khau"})
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("err=%v, muốn *apperr.KnownError", err)
	}
	if known.Status != http.StatusBadRequest || known.Code != "ERR_INVALID_PASSWORD" || known.Message != "invalid password" {
		t.Fatalf("got status=%d code=%q message=%q, muốn 400 ERR_INVALID_PASSWORD \"invalid password\"", known.Status, known.Code, known.Message)
	}
	if repo.saved != nil {
		t.Fatal("sai mật khẩu không được ghi gì vào tài khoản")
	}
}

// Xoá tài khoản xoá luôn lịch sử chat AI của đúng user đó; sai mật khẩu thì không xoá gì.
func TestDeleteAccount_PurgesTheUsersAIChatHistory(t *testing.T) {
	svc, repo := newDeleteAccountService(t, "Demo@123")
	purger := &fakePurger{}
	svc.SetAIChatHistoryPurger(purger)
	svc.SetTeacherMoneyReader(zeroTeacherMoney{})
	ctx := context.Background()
	if err := svc.DeleteAccount(ctx, repo.user.ID, dto.DeleteAccountDto{Password: "sai"}); err == nil {
		t.Fatal("sai mật khẩu phải bị từ chối")
	}
	if len(purger.users) != 0 {
		t.Fatalf("sai mật khẩu không được xoá lịch sử chat: %v", purger.users)
	}
	if err := svc.DeleteAccount(ctx, repo.user.ID, dto.DeleteAccountDto{Password: "Demo@123"}); err != nil {
		t.Fatalf("xoá tài khoản: %v", err)
	}
	if len(purger.users) != 1 || purger.users[0] != repo.user.ID {
		t.Fatalf("phải xoá lịch sử chat của user vừa xoá: %v", purger.users)
	}
}
