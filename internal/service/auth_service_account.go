package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// ErrInvalidDeletePassword (#142 M1): DELETE /auth/me sai mật khẩu -> 400 ERR_INVALID_PASSWORD. Giữ message "invalid password"
// vì web cũ nhận ra mật khẩu sai qua câu này.
var ErrInvalidDeletePassword = apperr.BadRequestCode("ERR_INVALID_PASSWORD", "invalid password")

// ErrAccountHasBalance (QA8 T10, C22): giảng viên còn số dư ví hoặc yêu cầu rút tiền đang xử lý thì chưa xoá được tài khoản
// (xoá = khoá đăng nhập, tiền còn lại không rút được nữa). Mã ổn định để web hiện đúng hướng dẫn.
var ErrAccountHasBalance = apperr.ConflictCode("ERR_ACCOUNT_HAS_BALANCE",
	"Ví của bạn còn số dư hoặc còn yêu cầu rút tiền đang xử lý. Hãy rút hết và chờ yêu cầu hoàn tất trước khi xoá tài khoản.")

// Lỗi xoá tài khoản bằng OTP (tài khoản không có mật khẩu). Mã ổn định để app hiện đúng bước.
var (
	ErrDeletePasswordRequired         = apperr.BadRequestCode("ERR_PASSWORD_REQUIRED", "Vui lòng nhập mật khẩu để xoá tài khoản.")
	ErrDeleteOTPRequired              = apperr.BadRequestCode("ERR_OTP_REQUIRED", "Tài khoản chưa có mật khẩu: hãy nhập mã xác nhận đã gửi tới email.")
	ErrDeleteOTPInvalid               = apperr.BadRequestCode("ERR_INVALID_OTP", "Mã xác nhận không đúng.")
	ErrDeleteOTPExpired               = apperr.BadRequestCode("ERR_OTP_EXPIRED", "Mã xác nhận đã hết hạn hoặc chưa được gửi. Hãy lấy mã mới.")
	ErrDeleteOTPTooManyTries          = &apperr.KnownError{Status: 429, Code: "ERR_OTP_TOO_MANY_ATTEMPTS", Message: "Nhập sai quá nhiều lần. Hãy lấy mã mới."}
	ErrDeleteOTPNotApplicable         = apperr.BadRequestCode("ERR_HAS_PASSWORD", "Tài khoản có mật khẩu: hãy xác nhận xoá bằng mật khẩu.")
	ErrDeleteOTPUnavailable           = &apperr.KnownError{Status: 503, Code: "ERR_OTP_UNAVAILABLE", Message: "Chưa gửi được mã xác nhận, vui lòng thử lại sau."}
	accountDeleteOTPMaxAttempts int64 = 5
)

// accountDeleteOTP: dữ liệu OTP xoá tài khoản lưu ở Redis (chỉ hash, gắn với email lúc gửi).
type accountDeleteOTP struct {
	OTPHash string `json:"otp_hash"`
	Email   string `json:"email"`
}

// RequestAccountDeleteOTP — POST /auth/me/delete-otp: gửi OTP 6 số tới email của tài khoản KHÔNG có mật khẩu (OAuth) để xác
// nhận xoá. Tài khoản có mật khẩu bị từ chối (không hạ chuẩn xác minh). Gửi lại ghi đè mã cũ và đặt lại số lần sai.
func (s *AuthService) RequestAccountDeleteOTP(ctx context.Context, userID uuid.UUID) error {
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to find user: %w", err)
	}
	if user == nil || !user.IsActive {
		return errors.New("user not found")
	}
	if userHasPassword(user.PasswordHash) {
		return ErrDeleteOTPNotApplicable
	}
	if s.redisClient == nil {
		return ErrDeleteOTPUnavailable
	}
	otp, err := utils.GenerateOTP(6)
	if err != nil {
		return fmt.Errorf("generate otp: %w", err)
	}
	email := utils.NormalizeEmail(user.Email)
	raw, err := json.Marshal(accountDeleteOTP{OTPHash: utils.HashOTP(otp, email), Email: email})
	if err != nil {
		return err
	}
	pipe := s.redisClient.TxPipeline()
	pipe.Set(ctx, constants.KeyAccountDeleteOTP(userID.String()), raw, otpTTL)
	pipe.Del(ctx, constants.KeyAccountDeleteOTPFails(userID.String()))
	if _, err := pipe.Exec(ctx); err != nil {
		return ErrDeleteOTPUnavailable
	}
	utils.SafeGo(func() {
		if err := utils.SendDeleteAccountOTP(s.cfg, email, otp); err != nil {
			log.Printf("[WARN] Failed to send account deletion OTP for user %s: %v", userID, err)
		}
	})
	return nil
}

// verifyAccountDeleteOTP kiểm OTP xoá tài khoản. Mỗi lần thử (đúng hay sai) giữ một lượt bằng INCR TRƯỚC khi so mã, nên
// gửi song song cũng không thử quá accountDeleteOTPMaxAttempts lần; lượt cuối mà sai thì huỷ mã. Lỗi Redis: từ chối.
// Không xoá mã ở đây: claimAccountDeleteOTP xoá sau khi qua mọi điều kiện xoá (vd ví còn tiền thì mã vẫn dùng lại được).
func (s *AuthService) verifyAccountDeleteOTP(ctx context.Context, userID uuid.UUID, email, otp string) error {
	if otp == "" {
		return ErrDeleteOTPRequired
	}
	if s.redisClient == nil {
		return ErrDeleteOTPUnavailable
	}
	key, failsKey := constants.KeyAccountDeleteOTP(userID.String()), constants.KeyAccountDeleteOTPFails(userID.String())
	raw, err := s.redisClient.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return ErrDeleteOTPExpired
	}
	if err != nil {
		return fmt.Errorf("read delete otp: %w", err)
	}
	var data accountDeleteOTP
	if json.Unmarshal([]byte(raw), &data) != nil || data.Email != utils.NormalizeEmail(email) {
		_ = s.redisClient.Del(ctx, key, failsKey).Err()
		return ErrDeleteOTPExpired
	}
	tries, err := s.redisClient.Incr(ctx, failsKey).Result()
	if err != nil {
		return fmt.Errorf("count delete otp attempts: %w", err)
	}
	_ = s.redisClient.Expire(ctx, failsKey, otpTTL).Err()
	if tries > accountDeleteOTPMaxAttempts {
		_ = s.redisClient.Del(ctx, key, failsKey).Err()
		return ErrDeleteOTPTooManyTries
	}
	if !utils.VerifyOTP(otp, data.OTPHash, data.Email) {
		if tries >= accountDeleteOTPMaxAttempts {
			_ = s.redisClient.Del(ctx, key, failsKey).Err()
			return ErrDeleteOTPTooManyTries
		}
		return ErrDeleteOTPInvalid
	}
	return nil
}

// claimAccountDeleteOTP: dùng mã một lần. Chỉ một request xoá được key; request song song cùng mã nhận hết hạn.
func (s *AuthService) claimAccountDeleteOTP(ctx context.Context, userID uuid.UUID) error {
	key, failsKey := constants.KeyAccountDeleteOTP(userID.String()), constants.KeyAccountDeleteOTPFails(userID.String())
	if n, err := s.redisClient.Del(ctx, key).Result(); err != nil || n != 1 {
		return ErrDeleteOTPExpired
	}
	_ = s.redisClient.Del(ctx, failsKey).Err()
	return nil
}

// TeacherMoneyReader: phần đọc ví giảng viên mà DeleteAccount cần (repository.WalletRepository thoả mãn).
type TeacherMoneyReader interface {
	GetTeacherEarnings(teacherID uuid.UUID) (*repository.TeacherEarningsRow, error)
	GetTeacherPayoutSums(teacherID uuid.UUID) (repository.TeacherPayoutSums, error)
}

// ensureNoTeacherMoney trả ErrAccountHasBalance khi số dư khả dụng > 0 (cùng công thức availableBalance của ví) hoặc còn yêu
// cầu rút pending/approved. Người dùng không có khoá học bán được có thu nhập 0 nên không bị chặn.
func (s *AuthService) ensureNoTeacherMoney(userID uuid.UUID) error {
	if s.teacherMoney == nil {
		return errors.New("teacher money reader is not configured")
	}
	earnings, err := s.teacherMoney.GetTeacherEarnings(userID)
	if err != nil {
		return fmt.Errorf("failed to read teacher earnings: %w", err)
	}
	sums, err := s.teacherMoney.GetTeacherPayoutSums(userID)
	if err != nil {
		return fmt.Errorf("failed to read teacher payouts: %w", err)
	}
	if sums.Open.IsPositive() || availableBalance(earnings.TotalEarnings, sums).IsPositive() {
		return ErrAccountHasBalance
	}
	return nil
}

// DeleteAccount verifies the user's password then soft-deletes the account
// by setting IsActive = false and revoking all sessions.
func (s *AuthService) DeleteAccount(ctx context.Context, userID uuid.UUID, req dto.DeleteAccountDto) error {
	// 1. Get user
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to find user: %w", err)
	}
	if user == nil {
		return errors.New("user not found")
	}

	// 2. Xác minh chủ tài khoản: có mật khẩu thì so mật khẩu; tài khoản OAuth chưa có mật khẩu thì dùng OTP gửi email
	// (Discord bug-report: tài khoản Google/Facebook luôn nhận ERR_INVALID_PASSWORD, không xoá được).
	if userHasPassword(user.PasswordHash) {
		if req.Password == "" {
			return ErrDeletePasswordRequired
		}
		if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
			return ErrInvalidDeletePassword
		}
	} else if err := s.verifyAccountDeleteOTP(ctx, userID, user.Email, req.OTP); err != nil {
		return err
	}

	// 3. Còn tiền trong ví giảng viên thì chưa cho xoá (sau bước mật khẩu để không lộ tình trạng ví cho người lạ)
	if err := s.ensureNoTeacherMoney(userID); err != nil {
		return err
	}
	// GD0: chủ tổ chức duy nhất của một tổ chức còn hoạt động không xoá được tài khoản (tổ chức sẽ không còn ai quản lý).
	// Kiểm sớm (chỉ đọc) để không tiêu OTP khi chắc chắn bị chặn; kiểm lại có khoá cùng lúc khoá tài khoản ở bước 4.
	if s.userOrgRoleRepo != nil {
		owned, err := s.userOrgRoleRepo.SoleOwnedLiveOrganizations(ctx, userID)
		if err != nil {
			return fmt.Errorf("failed to check organization ownership: %w", err)
		}
		if len(owned) > 0 {
			return ErrLastOrgOwner
		}
	}
	if !userHasPassword(user.PasswordHash) {
		if err := s.claimAccountDeleteOTP(ctx, userID); err != nil {
			return err
		}
	}

	// 4. Soft-delete: mark inactive
	now := time.Now()
	user.IsActive = false
	user.SelfDeletedAt = &now // Q9-PG-05: Login dựa vào dấu này để báo "đã bị xoá" thay vì "đã bị khoá"
	if s.userOrgRoleRepo != nil {
		// Kiểm "không phải chủ duy nhất" và khoá tài khoản trong MỘT transaction giữ khoá dòng chủ tổ chức, để xoá tài khoản
		// và gỡ vai chủ còn lại (hoặc hai chủ cùng xoá tài khoản) không làm tổ chức mất hết chủ.
		err := s.userOrgRoleRepo.DeactivateUnlessSoleOwner(ctx, userID, func(tx *gorm.DB) error {
			return tx.Save(user).Error
		})
		if errors.Is(err, repository.ErrLastOrgOwner) {
			return ErrLastOrgOwner
		}
		if err != nil {
			return fmt.Errorf("failed to deactivate account: %w", err)
		}
	} else if err := s.userRepo.UpdateUser(ctx, user); err != nil {
		return fmt.Errorf("failed to deactivate account: %w", err)
	}

	// Nội dung chat AI có thể chứa điểm số, lịch học của con...: xoá cùng tài khoản. Lỗi chỉ được log, không chặn xoá tài khoản.
	if s.chatPurger != nil {
		if err := s.chatPurger.DeleteByUser(ctx, userID); err != nil {
			log.Printf("[WARN] Failed to purge AI chat history for user %s: %v", userID, err)
		}
	}

	// 5. Revoke all sessions
	if err := s.LogoutAllDevice(ctx, userID); err != nil {
		log.Printf("[WARN] Failed to logout all devices for user %s: %v", userID, err)
	}

	return nil
}
