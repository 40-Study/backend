package service

import (
	"strings"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// userResponseFromModel dựng object user trả cho client từ bản ghi users. Mọi đường đăng nhập (mật khẩu, OAuth, chọn
// vai trò/hồ sơ/tổ chức, đổi vai trò) và GET /auth/me dùng chung hàm này để user trong response đăng nhập có đủ
// full_name, avatar_url... giống /auth/me: trước đây mỗi nơi tự dựng và vài nơi bỏ sót full_name, nên app hiện
// username hoặc "User" tới khi gọi /auth/me.
func userResponseFromModel(user *model.User) dto.UserResponseDto {
	var dob *string
	if user.DateOfBirth != nil {
		f := user.DateOfBirth.Format("2006-01-02")
		dob = &f
	}
	return dto.UserResponseDto{
		ID:                user.ID,
		Username:          user.UserName,
		Email:             user.Email,
		FullName:          user.FullName,
		Phone:             user.Phone,
		AvatarUrl:         user.AvatarURL,
		DateOfBirth:       dob,
		Bio:               user.Bio,
		IsActive:          user.IsActive,
		CreatedAt:         user.CreatedAt.Format(time.RFC3339),
		PasswordChangedAt: utils.FormatTimestampPtr(user.PasswordChangedAt),
		HasPassword:       hasPasswordPtr(user.PasswordHash),
	}
}

// userHasPassword: false với hash giữ chỗ của tài khoản OAuth ("$oauth$...") hoặc rỗng.
func userHasPassword(hash string) bool {
	return hash != "" && !strings.HasPrefix(hash, "$oauth$")
}

func hasPasswordPtr(hash string) *bool { b := userHasPassword(hash); return &b }

func userPtr(u dto.UserResponseDto) *dto.UserResponseDto { return &u }
