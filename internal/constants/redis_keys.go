package constants

import (
	"fmt"

	"github.com/google/uuid"
)

// Redis key prefixes for auth
const (
	PrefixUserVersion  = "auth:user_version"
	PrefixSession      = "auth:session"
	PrefixRefresh      = "auth:refresh"
	PrefixPendingLogin = "pending_login"
	// PrefixOAuthState: state của một lượt OAuth (provider, thiết bị, redirect_uri/PKCE của app mobile), dùng một lần.
	PrefixOAuthState = "oauth:state"
	// PrefixOAuthMobileCode: mã một lần app mobile đổi lấy phiên đăng nhập; key là SHA-256 của mã, không lưu mã thô.
	PrefixOAuthMobileCode = "oauth:mobile_code"
	PrefixUserCache       = "user_cache"
	PrefixLoginAttempts   = "login_attempts"
	PrefixLoginLocked     = "login_locked"
	PrefixRegisterOTP     = "register:otp"
	PrefixPasswordReset   = "password_reset:otp"
	// PrefixAccountDeleteOTP: OTP xác nhận xoá tài khoản cho tài khoản không có mật khẩu (OAuth). Key ...:fails đếm lần sai.
	PrefixAccountDeleteOTP = "account_delete:otp"
	// PrefixAccountLocked (Phase 1 quản lý người dùng): marker riêng cho lý do "tài khoản bị
	// admin khoá" — user_version cũng bump khi đổi mật khẩu/đăng xuất nơi khác, nên
	// AuthMiddleware không thể suy ra lý do CHỈ từ user_version lệch. Set/Del cùng lúc với
	// is_active trong UserAdminService, không TTL (tồn tại tới khi mở khoá).
	PrefixAccountLocked         = "auth:account_locked"
	PrefixParentInviteRateLimit = "parent_invite:rate" // key lưu số lần gửi lời mời phụ huynh trong 24 giờ của mỗi học sinh, format: parent_invite:rate:{studentID}

	// Schedule & Timetable
	PrefixScheduleCache  = "schedules:class"
	PrefixSessionCache   = "sessions:class"
	PrefixTimetableCache = "timetable:user"

	// Quiz
	PrefixQuizCache    = "quiz"
	PrefixAttemptCache = "quiz_attempt"

	// Grade
	PrefixGradeBookCache = "gradebook:class"

	// Exercise
	PrefixExerciseCache = "exercise"

	// Review
	PrefixReviewRating = "course_rating"

	// Certificate
	PrefixCertVerify = "cert_verify"
)

func KeyParentInviteRateLimit(studentID uuid.UUID) string {
	return fmt.Sprintf("%s:%s", PrefixParentInviteRateLimit, studentID)
}

func KeyOAuthState(state string) string {
	return fmt.Sprintf("%s:%s", PrefixOAuthState, state)
}

func KeyOAuthMobileCode(codeHash string) string {
	return fmt.Sprintf("%s:%s", PrefixOAuthMobileCode, codeHash)
}

func KeyUserVersion(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixUserVersion, userID)
}

func KeySession(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixSession, userID)
}

func KeyRefresh(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixRefresh, userID)
}

func KeyPendingLogin(sessionToken string) string {
	return fmt.Sprintf("%s:%s", PrefixPendingLogin, sessionToken)
}

func KeyUserCache(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixUserCache, userID)
}

func KeyLoginAttempts(email string) string {
	return fmt.Sprintf("%s:%s", PrefixLoginAttempts, email)
}

func KeyLoginLocked(email string) string {
	return fmt.Sprintf("%s:%s", PrefixLoginLocked, email)
}

func KeyRegisterOTP(email string) string {
	return fmt.Sprintf("%s:%s", PrefixRegisterOTP, email)
}

func KeyAccountDeleteOTP(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixAccountDeleteOTP, userID)
}

func KeyAccountDeleteOTPFails(userID string) string {
	return fmt.Sprintf("%s:%s:fails", PrefixAccountDeleteOTP, userID)
}

func KeyPasswordReset(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixPasswordReset, userID)
}

func KeyAccountLocked(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixAccountLocked, userID)
}

// PrefixRoleChanged (Phase 3 duyệt giáo viên): lưu GIÁ TRỊ user_version tại thời điểm bump do
// ĐỔI VAI TRÒ (admin duyệt hồ sơ giáo viên). Khi user_version hiện tại == giá trị này, lần bump
// gần nhất là đổi vai trò (không phải đăng xuất mọi nơi/khoá tài khoản/đổi mật khẩu) nên
// RefreshToken được phép cấp token mới thay vì bắt đăng nhập lại — quyết định #6.
const PrefixRoleChanged = "auth:role_changed_version"

func KeyRoleChanged(userID string) string {
	return fmt.Sprintf("%s:%s", PrefixRoleChanged, userID)
}

// PrefixOrgOwnerTransfer (GD0 B0d): yêu cầu chuyển quyền sở hữu tổ chức đang chờ người nhận xác nhận bằng OTP, MỘT yêu cầu
// mỗi tổ chức (yêu cầu mới ghi đè). Giá trị JSON {from,to,keep_as,otp_hash,email,expires_at}, chỉ lưu hash của OTP.
// Key ...:fails đếm lần nhập sai.
const PrefixOrgOwnerTransfer = "org_owner_transfer"

func KeyOrgOwnerTransfer(orgID string) string {
	return fmt.Sprintf("%s:%s", PrefixOrgOwnerTransfer, orgID)
}

func KeyOrgOwnerTransferFails(orgID string) string {
	return fmt.Sprintf("%s:%s:fails", PrefixOrgOwnerTransfer, orgID)
}

// KeyOrgOwnerTransferInitiatorOTP (GD0 B0d, review verify): OTP xác nhận NGƯỜI CHUYỂN khi tài khoản chưa có mật khẩu (chỉ
// đăng nhập Google/Facebook). Giá trị JSON {otp_hash,email,target,keep_as}, chỉ lưu hash; key ...:fails đếm lần thử.
func KeyOrgOwnerTransferInitiatorOTP(orgID, userID string) string {
	return fmt.Sprintf("%s:%s:initiator:%s", PrefixOrgOwnerTransfer, orgID, userID)
}

func KeyOrgOwnerTransferInitiatorOTPFails(orgID, userID string) string {
	return fmt.Sprintf("%s:%s:initiator:%s:fails", PrefixOrgOwnerTransfer, orgID, userID)
}
