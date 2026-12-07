package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/thirdparty/oauth"
	"study.com/v1/internal/utils"
)

type OAuthService struct {
	cfg                 *config.Config
	redisClient         *redis.Client
	userRepo            repository.UserRepositoryInterface
	oauthRepo           repository.OAuthProviderRepositoryInterface
	userSystemRoleRepo  repository.UserSystemRoleRepositoryInterface
	systemRoleRepo      repository.SystemRoleRepositoryInterface
	authService         *AuthService
	parentInvitationSvc ParentInvitationServiceInterface

	// Map provider name → provider implementation
	// Thay vì hardcode từng provider, dùng map để lookup
	// Key: "github", "google", "facebook"
	providers map[string]oauth.OAuthProvider

	// userNameGen thay bộ sinh user_name (chỉ test dùng để ép va chạm); nil = utils.NewSafeUserName.
	userNameGen func(fullName *string) (string, error)

	// loginFn thay authService.LoginWithOAuth (chỉ test dùng, để kiểm luồng đổi mã mà không cần Postgres); nil = mặc định.
	loginFn func(ctx context.Context, user *model.User, deviceInfo dto.DeviceInfoDTO) (*dto.LoginResponseDto, error)
}

type OAuthServiceInterface interface {
	// GetAuthURL tạo URL redirect tới provider (GitHub/Google/Facebook) + lưu state vào Redis.
	// opts.RedirectURI khác rỗng = luồng app mobile (bắt buộc nằm trong allowlist + PKCE S256).
	GetAuthURL(ctx context.Context, providerName string, deviceInfo *dto.DeviceInfoDTO, opts dto.OAuthStartOptions) (string, error)
	// ConsumeState lấy và xoá NGUYÊN TỬ state (dùng một lần). Khi state tồn tại nhưng sai provider vẫn trả state kèm
	// lỗi để handler biết lượt này thuộc app mobile hay web mà báo lỗi đúng nơi.
	ConsumeState(ctx context.Context, providerName, state string) (*dto.OAuthState, error)
	// HandleCallback (luồng web) đổi code với provider, tìm/tạo user rồi đăng nhập.
	HandleCallback(ctx context.Context, st *dto.OAuthState, code string) (*dto.LoginResponseDto, error)
	// HandleMobileCallback (luồng app) đổi code với provider, tìm/tạo user rồi cấp mã một lần cho app (KHÔNG cấp token).
	HandleMobileCallback(ctx context.Context, st *dto.OAuthState, code string) (string, error)
	// ExchangeMobileCode đổi mã một lần + code_verifier lấy phản hồi đăng nhập (cùng dạng POST /auth/login).
	ExchangeMobileCode(ctx context.Context, req dto.OAuthExchangeRequestDto) (*dto.LoginResponseDto, error)
	// IsAllowedMobileRedirectURI: redirect_uri có nằm CHÍNH XÁC trong allowlist MOBILE_OAUTH_REDIRECT_URIS không.
	IsAllowedMobileRedirectURI(uri string) bool
	// ListLinkedAccounts trả về danh sách provider đã liên kết với user
	ListLinkedAccounts(ctx context.Context, userID uuid.UUID) ([]dto.LinkedAccountDTO, error)
	// DisconnectProvider ngắt liên kết một provider khỏi user
	DisconnectProvider(ctx context.Context, userID uuid.UUID, providerName string) error
	// EnabledProviders trả về tên các provider đã cấu hình đủ (client ID, secret, redirect URL).
	EnabledProviders() []string
}

func NewOAuthService(
	cfg *config.Config,
	redisClient *redis.Client,
	userRepo repository.UserRepositoryInterface,
	oauthRepo repository.OAuthProviderRepositoryInterface,
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface,
	systemRoleRepo repository.SystemRoleRepositoryInterface,
	authService *AuthService,
	providers map[string]oauth.OAuthProvider,
) *OAuthService {
	return &OAuthService{
		cfg:                cfg,
		redisClient:        redisClient,
		userRepo:           userRepo,
		oauthRepo:          oauthRepo,
		userSystemRoleRepo: userSystemRoleRepo,
		systemRoleRepo:     systemRoleRepo,
		authService:        authService,
		providers:          providers,
	}
}

func (s *OAuthService) SetParentInvitationService(svc ParentInvitationServiceInterface) {
	s.parentInvitationSvc = svc
}

// GetAuthURL tạo URL redirect tới provider + lưu state vào Redis chống CSRF
// providerName: "github", "google", "facebook"
// Hoạt động cho mọi provider nhờ interface OAuthProvider
func (s *OAuthService) GetAuthURL(ctx context.Context, providerName string, deviceInfo *dto.DeviceInfoDTO, opts dto.OAuthStartOptions) (string, error) {
	// Tìm provider trong map
	provider, ok := s.providers[providerName]
	if !ok {
		return "", newOAuthError(OAuthErrUnsupportedProvider, fmt.Sprintf("unsupported oauth provider: %s", providerName))
	}

	// mode=link: chưa có luồng liên kết gắn với user ĐÃ đăng nhập (route bắt đầu là điều hướng trình duyệt, không mang
	// access token). Trước đây backend lặng lẽ bỏ qua và ĐĂNG NHẬP luôn — người dùng tưởng đang liên kết nhưng thực ra
	// bị chuyển sang tài khoản khác. Nay từ chối rõ ràng.
	if err := validateOAuthMode(opts.Mode); err != nil {
		return "", err
	}

	stateData := dto.OAuthState{
		Provider:   providerName,
		DeviceID:   deviceInfo.DeviceID,
		DeviceName: deviceInfo.DeviceName,
		OS:         deviceInfo.OS,
	}
	if opts.RedirectURI != "" {
		if err := s.validateMobileStart(deviceInfo, opts); err != nil {
			return "", err
		}
		stateData.RedirectURI = opts.RedirectURI
		stateData.CodeChallenge = opts.CodeChallenge
	}

	// state phải đủ dài và đủ ngẫu nhiên để tránh bị đoán trước dẫn đến tấn công CSRF
	state := utils.GenerateShortCode(32)
	if state == "" {
		return "", errors.New("failed to generate oauth state")
	}

	// Lưu device info + tên provider (+ redirect_uri/PKCE của app) vào Redis với TTL 10 phút
	// để sau này khi callback về có thể kiểm tra tính hợp lệ của state
	// và lấy thông tin thiết bị ra để tạo session
	stateBytes, err := json.Marshal(stateData)
	if err != nil {
		return "", fmt.Errorf("marshal state data: %w", err)
	}
	if err := s.redisClient.Set(ctx, constants.KeyOAuthState(state), stateBytes, oauthStateTTL).Err(); err != nil {
		return "", fmt.Errorf("save oauth state: %w", err)
	}

	// Gọi provider.GetAuthURL — mỗi provider tự build URL theo API riêng
	authURL := provider.GetAuthURL(state)
	return authURL, nil
}

// ConsumeState lấy state từ Redis và xoá trong CÙNG một lệnh GETDEL (chống CSRF + replay). Bản cũ GET rồi DEL riêng
// nên hai callback song song cùng một state đều qua được kiểm tra.
func (s *OAuthService) ConsumeState(ctx context.Context, providerName, state string) (*dto.OAuthState, error) {
	if state == "" {
		return nil, newOAuthError(OAuthErrInvalidState, "missing code or state")
	}
	stateData, err := s.redisClient.GetDel(ctx, constants.KeyOAuthState(state)).Result()
	if err == redis.Nil {
		return nil, newOAuthError(OAuthErrInvalidState, "invalid or expired OAuth state, please try again")
	}
	if err != nil {
		return nil, fmt.Errorf("get oauth state: %w", err)
	}

	var oauthState dto.OAuthState
	if err := json.Unmarshal([]byte(stateData), &oauthState); err != nil {
		return nil, fmt.Errorf("parse oauth state: %w", err)
	}

	// Verify provider trong state khớp với provider từ URL callback
	// Tránh trường hợp attacker dùng state của GitHub cho callback của Google.
	// Vẫn trả state để handler báo lỗi về đúng nơi (app hay web); state đã bị xoá nên không dùng lại được.
	if oauthState.Provider != providerName {
		return &oauthState, newOAuthError(OAuthErrInvalidState,
			fmt.Sprintf("state provider mismatch: expected %s, got %s", oauthState.Provider, providerName))
	}
	return &oauthState, nil
}

// HandleCallback (luồng web) xử lý callback từ provider sau khi user authorize; state đã được ConsumeState kiểm.
//
// Flow:
// 1. Trao đổi code lấy access token từ provider
// 2. Lấy thông tin user từ provider API
// 3. Tìm user trong hệ thống:
//   - Case A: Đã link provider trước đó → login trực tiếp
//   - Case B: Chưa link nhưng email trùng user đã verified → tạo link + login
//   - Case C: User mới hoàn toàn → tạo User + UserSystemRole + UserOAuthProvider
func (s *OAuthService) HandleCallback(ctx context.Context, st *dto.OAuthState, code string) (*dto.LoginResponseDto, error) {
	user, deviceInfo, err := s.resolveCallbackUser(ctx, st, code)
	if err != nil {
		return nil, err
	}
	return s.login(ctx, user, deviceInfo)
}

// resolveCallbackUser: phần chung của callback web và app — đổi code với provider, lấy thông tin user, tìm/tạo user.
func (s *OAuthService) resolveCallbackUser(ctx context.Context, st *dto.OAuthState, code string) (*model.User, dto.DeviceInfoDTO, error) {
	if st == nil || code == "" {
		return nil, dto.DeviceInfoDTO{}, newOAuthError(OAuthErrInvalidState, "missing code or state")
	}
	providerName := st.Provider

	// Tìm provider trong map
	provider, ok := s.providers[providerName]
	if !ok {
		return nil, dto.DeviceInfoDTO{}, newOAuthError(OAuthErrUnsupportedProvider, fmt.Sprintf("unsupported oauth provider: %s", providerName))
	}

	// Lấy thông tin thiết bị từ state data đã lưu lúc bắt đầu flow
	deviceInfo := dto.DeviceInfoDTO{
		DeviceID:   st.DeviceID,
		DeviceName: st.DeviceName,
		OS:         st.OS,
	}
	// Fallback nếu device info trống (ví dụ: browser không gửi)
	if deviceInfo.DeviceID == "" {
		deviceInfo.DeviceID = uuid.New().String()
	}
	if deviceInfo.DeviceName == "" {
		deviceInfo.DeviceName = "OAuth Browser"
	}
	if deviceInfo.OS == "" {
		deviceInfo.OS = "Unknown"
	}

	// ===== Trao đổi code lấy access token từ provider =====
	accessToken, err := provider.ExchangeCode(code)
	if err != nil {
		return nil, deviceInfo, wrapOAuthError(OAuthErrProvider, fmt.Errorf("exchange code with %s: %w", providerName, err))
	}

	// ===== Lấy thông tin user từ provider API =====
	// Mỗi provider trả về struct riêng, nhưng đều chuẩn hóa thành OAuthUserInfo
	userInfo, err := provider.GetUserInfo(accessToken)
	if err != nil {
		return nil, deviceInfo, wrapOAuthError(OAuthErrProvider, fmt.Errorf("get user info from %s: %w", providerName, err))
	}

	// ===== Tìm user trong hệ thống =====
	user, err := s.findOrCreateUser(ctx, providerName, userInfo)
	return user, deviceInfo, err
}

// login gọi AuthService.LoginWithOAuth (hoặc loginFn trong test).
func (s *OAuthService) login(ctx context.Context, user *model.User, deviceInfo dto.DeviceInfoDTO) (*dto.LoginResponseDto, error) {
	if s.loginFn != nil {
		return s.loginFn(ctx, user, deviceInfo)
	}
	return s.authService.LoginWithOAuth(ctx, user, deviceInfo)
}

// findOrCreateUser xử lý logic chung cho mọi provider:
// tìm user đã link, link email trùng, hoặc tạo user mới. Chỉ trả user; đăng nhập do bên gọi quyết định
// (web đăng nhập ngay, app mobile hoãn tới lúc đổi mã).
func (s *OAuthService) findOrCreateUser(
	ctx context.Context,
	providerName string,
	userInfo *oauth.OAuthUserInfo,
) (*model.User, error) {
	// Kiểm tra xem đã có user nào liên kết với provider account này chưa (qua bảng user_oauth_providers)
	existingOAuth, err := s.oauthRepo.FindByProviderAndProviderUserID(ctx, providerName, userInfo.ProviderUserID)
	if err != nil {
		return nil, fmt.Errorf("find oauth provider: %w", err)
	}

	// Case A: Đã link provider trước đó → login trực tiếp, không cần tạo gì thêm
	if existingOAuth != nil {
		user, err := s.userRepo.FindUserByID(ctx, existingOAuth.UserID)
		if err != nil {
			return nil, fmt.Errorf("find user: %w", err)
		}
		if user == nil {
			return nil, errors.New("linked user not found")
		}
		return user, nil
	}

	// Case B: Chưa link provider — kiểm tra xem có user nào trùng email không
	// Nếu đã có user với email này rồi thì sẽ liên kết tài khoản provider với user đó
	if userInfo.Email != nil && *userInfo.Email != "" {
		// Email chưa được provider xác thực: KHÔNG tự liên kết vào tài khoản có sẵn (chiếm tài khoản) và cũng không
		// tạo tài khoản mới đánh dấu IsVerified (giữ chỗ email của người khác). Không đăng nhập.
		if !userInfo.EmailVerified {
			return nil, newOAuthError(OAuthErrEmailUnverified, fmt.Sprintf("your %s email is not verified", providerName))
		}

		existingUser, err := s.userRepo.FindUserByEmail(ctx, *userInfo.Email)
		if err != nil {
			return nil, fmt.Errorf("find user by email: %w", err)
		}

		if existingUser != nil {
			// Chỉ auto-link nếu account đã verified — tránh trường hợp
			// attacker đăng ký email trước rồi dùng OAuth để chiếm account
			if !existingUser.IsVerified {
				return nil, newOAuthError(OAuthErrAccountNotVerified, "an account with this email exists but is not verified, please login with password first")
			}

			// Tạo bảng user_oauth_providers để lưu thông tin liên kết
			oauthRecord := &model.UserOAuthProvider{
				UserID:         existingUser.ID,
				Provider:       providerName,
				ProviderUserID: userInfo.ProviderUserID,
				Email:          userInfo.Email,
				AvatarURL:      userInfo.AvatarURL,
			}
			if err := s.oauthRepo.Create(ctx, oauthRecord); err != nil {
				return nil, fmt.Errorf("link %s to existing user: %w", providerName, err)
			}

			return existingUser, nil
		}
	}

	// Case C: User mới hoàn toàn — tạo account với đầy đủ các bảng liên quan
	if userInfo.Email == nil || *userInfo.Email == "" {
		return nil, newOAuthError(OAuthErrEmailRequired, fmt.Sprintf("your %s account does not have a verified email", providerName))
	}

	newUser, err := s.createOAuthUser(ctx, providerName, userInfo)
	if err != nil {
		return nil, fmt.Errorf("create oauth user: %w", err)
	}

	return newUser, nil
}

// createOAuthUser tạo user mới và tất cả các bảng liên quan khi đăng ký qua OAuth:
// 1. User — tạo user với placeholder password hash (bcrypt compare sẽ luôn fail)
// 2. UserSystemRole — gán role mặc định STUDENT
// 3. UserOAuthProvider — lưu liên kết giữa user và provider account
func (s *OAuthService) createOAuthUser(ctx context.Context, providerName string, userInfo *oauth.OAuthUserInfo) (*model.User, error) {
	// Tạo user mới với thông tin từ provider
	// PasswordHash dùng placeholder vì OAuth user không cần password,
	// nếu sau này user muốn set password thì sẽ có endpoint riêng
	// Provider không có username riêng (Google) để trống Username: sinh từ tên + hậu tố ngẫu nhiên, KHÔNG
	// từ email (issue #105: phần trước '@' làm lộ email ở leaderboard/contest/thành viên nhóm).
	if userInfo.Username == "" {
		generated, err := s.uniqueOAuthUserName(ctx, userInfo.Name)
		if err != nil {
			return nil, fmt.Errorf("generate user_name: %w", err)
		}
		userInfo.Username = generated
	}
	user := &model.User{
		Email:        *userInfo.Email,
		PasswordHash: "$oauth$no-password", // Placeholder — bcrypt compare sẽ luôn fail
		UserName:     userInfo.Username,
		FullName:     userInfo.Name,
		AvatarURL:    userInfo.AvatarURL,
		IsVerified:   true, // Đã verify qua provider
		IsActive:     true,
	}

	if err := s.userRepo.CreateUser(ctx, user); err != nil {
		// Nếu username bị trùng, thử thêm suffix ngẫu nhiên
		if strings.Contains(err.Error(), "user_name") || strings.Contains(err.Error(), "duplicate") {
			user.UserName = userInfo.Username + "_" + utils.GenerateShortCode(4)
			if err := s.userRepo.CreateUser(ctx, user); err != nil {
				return nil, fmt.Errorf("create user: %w", err)
			}
		} else {
			return nil, fmt.Errorf("create user: %w", err)
		}
	}

	// KHÔNG gán role mặc định — sau OAuth callback, FE sẽ redirect sang chọn role
	// User chọn role (STUDENT/TEACHER/PARENT) → gọi CreateProfile để tạo

	// Tạo bản ghi UserOAuthProvider để lưu liên kết giữa user mới và provider account
	// Sau này khi user login lại sẽ tìm qua bảng này (Case A ở trên)
	if err := s.oauthRepo.Create(ctx, &model.UserOAuthProvider{
		UserID:         user.ID,
		Provider:       providerName,
		ProviderUserID: userInfo.ProviderUserID,
		Email:          userInfo.Email,
		AvatarURL:      userInfo.AvatarURL,
	}); err != nil {
		return nil, fmt.Errorf("create oauth provider link: %w", err)
	}

	// Link pending parent invitations to the newly created user
	if s.parentInvitationSvc != nil && userInfo.Email != nil {
		_ = s.parentInvitationSvc.LinkInvitationToNewUser(ctx, user.Email, user.ID) // QA8 M1: email đã chuẩn hoá
	}

	return user, nil
}

// ListLinkedAccounts trả về danh sách các OAuth provider đã liên kết với user
func (s *OAuthService) ListLinkedAccounts(ctx context.Context, userID uuid.UUID) ([]dto.LinkedAccountDTO, error) {
	providers, err := s.oauthRepo.FindByUserID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("find linked accounts: %w", err)
	}

	result := make([]dto.LinkedAccountDTO, 0, len(providers))
	for _, p := range providers {
		result = append(result, dto.LinkedAccountDTO{
			Provider:    p.Provider,
			Email:       p.Email,
			ConnectedAt: p.CreatedAt,
		})
	}
	return result, nil
}

// DisconnectProvider ngắt liên kết một OAuth provider khỏi tài khoản user
// Chỉ cho phép nếu user còn ít nhất một phương thức xác thực khác (password hoặc provider khác)
func (s *OAuthService) DisconnectProvider(ctx context.Context, userID uuid.UUID, providerName string) error {
	// Lấy user để kiểm tra có password không
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("find user: %w", err)
	}
	if user == nil {
		return errors.New("user not found")
	}

	// Lấy danh sách provider đã liên kết
	providers, err := s.oauthRepo.FindByUserID(ctx, userID)
	if err != nil {
		return fmt.Errorf("find linked accounts: %w", err)
	}

	// Kiểm tra user có password thực sự không (không phải placeholder OAuth)
	hasPassword := userHasPassword(user.PasswordHash)

	// Cho phép disconnect nếu còn ít nhất 1 provider khác hoặc có password
	if !hasPassword && len(providers) <= 1 {
		return errors.New("cannot disconnect last authentication method")
	}

	return s.oauthRepo.DeleteByUserIDAndProvider(ctx, userID, providerName)
}
