package service

// Đăng nhập Google/Facebook từ app mobile (04/12/2026). Trước đây callback luôn redirect về web
// FrontendURL/oauth/callback?access_token=..., app không bao giờ nhận được phiên đăng nhập.
//
// Luồng (OAuth 2.0 cho app native, RFC 8252 + PKCE RFC 7636, theo khuyến nghị RFC 9700):
//  1. App tạo code_verifier ngẫu nhiên, mở trình duyệt hệ thống tới
//     GET /auth/oauth/:provider?redirect_uri=<deep link đã đăng ký>&code_challenge=<S256>&code_challenge_method=S256
//  2. redirect_uri phải khớp CHÍNH XÁC allowlist (MOBILE_OAUTH_REDIRECT_URIS); redirect_uri + code_challenge lưu trong
//     state phía server (Redis, dùng một lần, TTL 10 phút), không đi qua provider.
//  3. Callback: đổi code với provider, tìm/tạo user, rồi redirect về deep link kèm MÃ MỘT LẦN (không phải token).
//     Mã chỉ lưu dạng SHA-256 trong Redis, TTL 60 giây.
//  4. App gọi POST /auth/oauth/exchange {code, code_verifier, redirect_uri}: GETDEL mã (dùng một lần kể cả khi sai
//     verifier), so S256(code_verifier) với code_challenge, rồi mới đăng nhập (tạo phiên/token lúc này).
//
// Vì sao PKCE: custom scheme có thể bị app khác đăng ký trùng và chặn deep link. Kẻ chặn có mã nhưng không có
// code_verifier (chỉ nằm trong bộ nhớ app thật) nên mã vô dụng. PKCE cũng chặn login CSRF: mã của kẻ tấn công gắn với
// challenge của kẻ tấn công, app nạn nhân đổi bằng verifier của mình sẽ thất bại.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
)

const (
	// oauthStateTTL: thời gian người dùng có để đăng nhập ở trang provider.
	oauthStateTTL = 10 * time.Minute
	// OAuthMobileCodeTTL: mã một lần chỉ cần sống đủ để app nhận deep link rồi gọi exchange ngay.
	OAuthMobileCodeTTL = 60 * time.Second
)

// Mã lỗi gửi về app qua deep link (?error=<mã>). Chỉ là mã cố định, không bao giờ là câu lỗi thô của service.
const (
	OAuthErrInvalidRequest      = "invalid_request"
	OAuthErrLinkUnsupported     = "link_unsupported"
	OAuthErrUnsupportedProvider = "unsupported_provider"
	OAuthErrInvalidState        = "invalid_state"
	OAuthErrAccessDenied        = "access_denied"
	OAuthErrProvider            = "provider_error"
	OAuthErrAccountNotVerified  = "account_not_verified"
	OAuthErrEmailRequired       = "email_required"
	OAuthErrEmailUnverified     = "email_unverified"
	OAuthErrAccountDisabled     = "account_disabled"
	OAuthErrServer              = "server_error"
)

// ErrOAuthInvalidRedirectURI: redirect_uri không nằm trong allowlist. Handler trả 400 JSON, KHÔNG redirect về URI đó.
var ErrOAuthInvalidRedirectURI = errors.New("redirect_uri is not allowed")

// OAuthError gắn mã lỗi ổn định cho app mà vẫn giữ nguyên câu lỗi cũ (luồng web vẫn nhận ?error=<câu lỗi> như trước).
type OAuthError struct {
	Code    string
	Message string
	Err     error
}

func (e *OAuthError) Error() string { return e.Message }
func (e *OAuthError) Unwrap() error { return e.Err }

func newOAuthError(code, message string) *OAuthError {
	return &OAuthError{Code: code, Message: message}
}

func wrapOAuthError(code string, err error) *OAuthError {
	return &OAuthError{Code: code, Message: err.Error(), Err: err}
}

// OAuthErrorCode trả mã lỗi cho deep link của app; lỗi không phân loại (DB, Redis, ...) thành server_error.
func OAuthErrorCode(err error) string {
	var oe *OAuthError
	if errors.As(err, &oe) && oe.Code != "" {
		return oe.Code
	}
	return OAuthErrServer
}

// errOAuthInvalidGrant: mã không có/hết hạn/đã dùng, sai code_verifier hoặc sai redirect_uri đều trả CÙNG một lỗi
// (như invalid_grant của RFC 6749) để không cho kẻ dò biết mã nào còn sống.
func errOAuthInvalidGrant() *apperr.KnownError {
	return apperr.BadRequestCode("ERR_OAUTH_INVALID_GRANT", "Mã đăng nhập không hợp lệ hoặc đã hết hạn, vui lòng đăng nhập lại")
}

var (
	// S256 của 32 byte = 43 ký tự base64url không padding (RFC 7636 §4.2).
	pkceChallengeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	// code_verifier: 43-128 ký tự unreserved (RFC 7636 §4.1).
	pkceVerifierRe = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

func validateOAuthMode(mode string) error {
	switch mode {
	case "", "login":
		return nil
	case "link":
		return newOAuthError(OAuthErrLinkUnsupported, "oauth account linking is not supported")
	default:
		return newOAuthError(OAuthErrInvalidRequest, "invalid oauth mode")
	}
}

// IsAllowedMobileRedirectURI so khớp CHÍNH XÁC (không tiền tố, không chuẩn hoá) với allowlist cấu hình.
func (s *OAuthService) IsAllowedMobileRedirectURI(uri string) bool {
	if uri == "" {
		return false
	}
	for _, allowed := range s.cfg.ResolvedMobileOAuthRedirectURIs() {
		if uri == allowed {
			return true
		}
	}
	return false
}

// validateMobileStart: điều kiện bắt buộc của luồng app. PKCE là BẮT BUỘC và chỉ nhận S256 (không nhận "plain": kẻ
// chặn được URL bắt đầu sẽ có luôn verifier).
func (s *OAuthService) validateMobileStart(deviceInfo *dto.DeviceInfoDTO, opts dto.OAuthStartOptions) error {
	if !s.IsAllowedMobileRedirectURI(opts.RedirectURI) {
		return ErrOAuthInvalidRedirectURI
	}
	if opts.CodeChallengeMethod != "S256" || !pkceChallengeRe.MatchString(opts.CodeChallenge) {
		return newOAuthError(OAuthErrInvalidRequest, "code_challenge (S256) is required")
	}
	// device_id phải là UUID (cùng ràng buộc với POST /auth/login); sai thì token mang device_id rỗng, không quản lý
	// được phiên theo thiết bị.
	if deviceInfo.DeviceID != "" {
		if _, err := uuid.Parse(deviceInfo.DeviceID); err != nil {
			return newOAuthError(OAuthErrInvalidRequest, "device_id must be a UUID")
		}
	}
	if len(deviceInfo.DeviceName) > 100 || len(deviceInfo.OS) > 50 {
		return newOAuthError(OAuthErrInvalidRequest, "device info too long")
	}
	return nil
}

// oauthMobileGrant: dữ liệu gắn với mã một lần. Chỉ lưu user_id, chưa có token: phiên đăng nhập chỉ được tạo khi app
// chứng minh được code_verifier, nên mã bị chặn mà không đổi được thì không để lại phiên/token nào.
type oauthMobileGrant struct {
	UserID        string            `json:"user_id"`
	Provider      string            `json:"provider"`
	RedirectURI   string            `json:"redirect_uri"`
	CodeChallenge string            `json:"code_challenge"`
	DeviceInfo    dto.DeviceInfoDTO `json:"device_info"`
}

// HandleMobileCallback (luồng app): đổi code với provider, tìm/tạo user rồi cấp mã một lần.
func (s *OAuthService) HandleMobileCallback(ctx context.Context, st *dto.OAuthState, code string) (string, error) {
	if !st.IsMobile() || st.CodeChallenge == "" {
		return "", newOAuthError(OAuthErrInvalidState, "invalid or expired OAuth state, please try again")
	}
	user, deviceInfo, err := s.resolveCallbackUser(ctx, st, code)
	if err != nil {
		return "", err
	}
	if !user.IsActive {
		return "", newOAuthError(OAuthErrAccountDisabled, "account is deactivated")
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate oauth mobile code: %w", err)
	}
	appCode := base64.RawURLEncoding.EncodeToString(raw)

	grant, err := json.Marshal(oauthMobileGrant{
		UserID:        user.ID.String(),
		Provider:      st.Provider,
		RedirectURI:   st.RedirectURI,
		CodeChallenge: st.CodeChallenge,
		DeviceInfo:    deviceInfo,
	})
	if err != nil {
		return "", fmt.Errorf("marshal oauth mobile grant: %w", err)
	}
	if err := s.redisClient.Set(ctx, constants.KeyOAuthMobileCode(hashOAuthMobileCode(appCode)), grant, OAuthMobileCodeTTL).Err(); err != nil {
		return "", fmt.Errorf("save oauth mobile code: %w", err)
	}
	return appCode, nil
}

// ExchangeMobileCode đổi mã một lần + code_verifier lấy phản hồi đăng nhập (cùng dạng POST /auth/login).
func (s *OAuthService) ExchangeMobileCode(ctx context.Context, req dto.OAuthExchangeRequestDto) (*dto.LoginResponseDto, error) {
	if req.Code == "" || req.RedirectURI == "" || !pkceVerifierRe.MatchString(req.CodeVerifier) {
		return nil, errOAuthInvalidGrant()
	}

	// GETDEL: mã bị huỷ ngay lần đổi đầu tiên, KỂ CẢ khi verifier sai — không cho thử lại nhiều verifier trên cùng mã.
	raw, err := s.redisClient.GetDel(ctx, constants.KeyOAuthMobileCode(hashOAuthMobileCode(req.Code))).Result()
	if err == redis.Nil {
		return nil, errOAuthInvalidGrant()
	}
	if err != nil {
		return nil, fmt.Errorf("get oauth mobile code: %w", err)
	}

	var grant oauthMobileGrant
	if err := json.Unmarshal([]byte(raw), &grant); err != nil {
		return nil, fmt.Errorf("parse oauth mobile grant: %w", err)
	}

	sum := sha256.Sum256([]byte(req.CodeVerifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(challenge), []byte(grant.CodeChallenge)) != 1 {
		return nil, errOAuthInvalidGrant()
	}
	if req.RedirectURI != grant.RedirectURI {
		return nil, errOAuthInvalidGrant()
	}

	userID, err := uuid.Parse(grant.UserID)
	if err != nil {
		return nil, fmt.Errorf("parse oauth mobile grant user: %w", err)
	}
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("find user: %w", err)
	}
	if user == nil {
		// User bị xoá trong khoảng giữa callback và exchange.
		return nil, errOAuthInvalidGrant()
	}
	if !user.IsActive {
		return nil, &apperr.KnownError{Status: http.StatusUnauthorized, Code: "ACCOUNT_LOCKED", Message: "Tài khoản đã bị khoá"}
	}
	return s.login(ctx, user, grant.DeviceInfo)
}

// hashOAuthMobileCode: Redis chỉ giữ SHA-256 của mã, người đọc được Redis (backup, MONITOR) không đổi được mã.
func hashOAuthMobileCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
