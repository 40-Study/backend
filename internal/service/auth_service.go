package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type AuthServiceInterface interface {
	// Auth
	RequestRegister(ctx context.Context, req dto.RegisterRequestDto) error
	Register(ctx context.Context, req dto.VerifyOtpRequestDto) (*dto.RegisterResponseDto, error)
	// ResendRegisterOTP (QA4-N07): gửi lại OTP đăng ký từ bản đăng ký server đang giữ.
	ResendRegisterOTP(ctx context.Context, email string) error
	Login(ctx context.Context, req dto.LoginRequestDto) (*dto.LoginResponseDto, error)
	RefreshToken(ctx context.Context, oldRefreshToken string) (*dto.RefreshTokenResponseDto, error)
	RequestPasswordReset(ctx context.Context, email string) error
	ResetPassword(ctx context.Context, req dto.ResetPasswordRequestDto) error
	// Role selection
	GetMyRoles(ctx context.Context, userID uuid.UUID) (*dto.GetMyRolesResponseDto, error)
	SelectRole(ctx context.Context, req dto.SelectRoleRequestDto) (*dto.SelectRoleResponseDto, error)
	SwitchRole(ctx context.Context, userID uuid.UUID, deviceID uuid.UUID, req dto.SwitchRoleRequestDto) (*dto.SelectRoleResponseDto, error)
	// SelectOrg đổi tổ chức đang hoạt động của user ĐÃ đăng nhập (access token), GIỮ NGUYÊN role
	// hiện tại và cấp lại access/refresh token mang active_org mới.
	// organization_id rỗng = chuyển về chế độ "Độc lập".
	SelectOrg(ctx context.Context, userID uuid.UUID, deviceID uuid.UUID, activeRole string, req dto.SelectOrgRequestDto) (*dto.SelectRoleResponseDto, error)
	// Profile management
	GetSystemRoleOptions(ctx context.Context) ([]dto.SystemRoleOptionDto, error)
	GetMyProfiles(ctx context.Context, userID uuid.UUID) ([]dto.ProfileDto, error)
	CreateProfile(ctx context.Context, userID uuid.UUID, req dto.CreateProfileRequestDto) (*dto.ProfileDto, error)
	DeleteProfile(ctx context.Context, userID uuid.UUID, profileID uuid.UUID) error
	// User info
	GetMe(ctx context.Context, userID uuid.UUID) (*dto.UserResponseDto, error)
	UpdateMe(ctx context.Context, userID uuid.UUID, req dto.UpdateMeRequestDto) (*dto.UserResponseDto, error)
	// Session
	GetAllDevices(ctx context.Context, userID, currentDeviceID uuid.UUID) ([]dto.DeviceSessionDto, error)
	Logout(ctx context.Context, userId, deviceId uuid.UUID) error
	LogoutAllDevice(ctx context.Context, userId uuid.UUID) error
	ChangePassword(ctx context.Context, userID uuid.UUID, req dto.ChangePasswordRequestDto) error
	// OAuth
	LoginWithOAuth(ctx context.Context, user *model.User, deviceInfo dto.DeviceInfoDTO) (*dto.LoginResponseDto, error)
	// Account security
	DeleteAccount(ctx context.Context, userID uuid.UUID, req dto.DeleteAccountDto) error
	RequestAccountDeleteOTP(ctx context.Context, userID uuid.UUID) error
}

type AuthService struct {
	cfg                *config.Config
	userRepo           repository.UserRepositoryInterface
	roleRepo           repository.RoleRepositoryInterface
	userOrgRoleRepo    repository.UserOrganizationRoleRepositoryInterface
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface
	systemRoleRepo     repository.SystemRoleRepositoryInterface
	userRoleRepo       repository.UserSystemRoleRepositoryInterface
	redisClient        *redis.Client

	parentInvitationSvc ParentInvitationServiceInterface
	teacherMoney        TeacherMoneyReader
	chatPurger          AIChatHistoryPurger
	parentLinks         ActiveParentLinkReader
}

// ActiveParentLinkReader đọc các liên kết phụ huynh đang active của một học viên.
type ActiveParentLinkReader interface {
	GetParentsByStudentID(ctx context.Context, studentID uuid.UUID) ([]model.ParentStudentRelation, error)
}

// SetActiveParentLinkReader nối kho liên kết phụ huynh để khoá sửa ngày sinh khi học viên đang liên kết
// (nil = không khoá).
func (s *AuthService) SetActiveParentLinkReader(r ActiveParentLinkReader) { s.parentLinks = r }

// errDateOfBirthLocked — học viên đang liên kết phụ huynh tự sửa ngày sinh (chốt 2026-12-04): phụ huynh
// khai ngày sinh khi liên kết và giá trị đó quyết định con dưới 18 có tự huỷ liên kết được không.
var errDateOfBirthLocked = apperr.ForbiddenCode("DOB_LOCKED_BY_PARENT_LINK",
	"Bạn đang liên kết với phụ huynh nên không thể tự sửa ngày sinh. Nếu ngày sinh sai, hãy nhờ phụ huynh hoặc quản trị viên hỗ trợ.")

// hasActiveParentLink: học viên có ít nhất một liên kết phụ huynh active.
func (s *AuthService) hasActiveParentLink(ctx context.Context, userID uuid.UUID) (bool, error) {
	if s.parentLinks == nil {
		return false, nil
	}
	rels, err := s.parentLinks.GetParentsByStudentID(ctx, userID)
	return len(rels) > 0, err
}

// InvalidateUserCache xoá cache GET /auth/me của một user (gọi khi dữ liệu hồ sơ đổi từ luồng khác).
func (s *AuthService) InvalidateUserCache(ctx context.Context, userID uuid.UUID) {
	if s.redisClient != nil {
		_ = s.redisClient.Del(ctx, constants.KeyUserCache(userID.String())).Err()
	}
}

// AIChatHistoryPurger xoá lịch sử chat AI của một user khi tài khoản bị xoá.
type AIChatHistoryPurger interface {
	DeleteByUser(ctx context.Context, userID uuid.UUID) error
}

// SetAIChatHistoryPurger nối kho lịch sử chat AI để DeleteAccount xoá luôn nội dung chat (nil = bỏ qua).
func (s *AuthService) SetAIChatHistoryPurger(p AIChatHistoryPurger) { s.chatPurger = p }

// Sentinel lỗi của luồng chọn/đổi tổ chức. Handler dùng errors.Is để map sang đúng HTTP status
// (LOW-7, review 260915) thay vì so khớp chuỗi thông báo — đổi câu chữ sẽ không âm thầm đổi status.
var (
	// ErrOrgNotBelongToUser — organization_id không nằm trong danh sách org user thật sự thuộc.
	ErrOrgNotBelongToUser = errors.New("user does not belong to this organization")
	// ErrInvalidOrgIDFormat — organization_id sai định dạng UUID.
	ErrInvalidOrgIDFormat = errors.New("invalid organization_id format")
	// ErrUserNotFound — không tìm thấy user theo user_id trong token.
	ErrUserNotFound = errors.New("user not found")
	// ErrActiveRoleNotResolvable (N2, review vong 2 260915): SwitchOrg chi tim currentRole trong
	// SYSTEM role cua user bang cach so ten voi active_role trong token. Neu role dang hoat dong
	// la MOT ORG ROLE (dat qua switch-role voi role_type=organization) hoac mot system role vua
	// bi thu hoi, khong co gi khop -> truoc day currentRole giu nguyen zero value va
	// completeLogin sinh token active_role="" mot cach IM LANG (khong loi, khong log). Tra loi
	// tuong minh nay thay vi de silent fallback tiep tuc — dung nguyen tac tai
	// development-principles.md "loi thay vi fallback im lang".
	ErrActiveRoleNotResolvable = errors.New("active role could not be resolved for this action — please switch role again")
	// ErrUserInactive (N6, review vong 2 260915): SwitchOrg cap lai ca access lan refresh token
	// ma khong kiem user.IsActive (Login:369 co kiem, SwitchOrg thi khong) — tai khoan vua bi vo
	// hieu hoa nhung con access token cu van gia han them duoc mot vong refresh 7 ngay qua route
	// nay.
	ErrUserInactive = errors.New("user account is inactive")
	// ErrAccountDeleted (Q9-PG-05): tài khoản không hoạt động do CHÍNH chủ tài khoản xoá (DELETE /auth/me), không phải
	// admin khoá. Bọc ErrUserInactive để mọi chỗ errors.Is(err, ErrUserInactive) (SwitchOrg, lockout) vẫn đúng.
	ErrAccountDeleted = fmt.Errorf("account was deleted by its owner: %w", ErrUserInactive)
)

// isSelfDeactivated: tài khoản không hoạt động do chính chủ xoá, nhận biết bằng dấu self_deleted_at mà DeleteAccount ghi.
// Mọi tài khoản không hoạt động khác (admin khoá, admin xoá mềm giảng viên, dữ liệu cũ không có dấu) giữ nguyên "bị khoá".
func isSelfDeactivated(user *model.User) bool {
	return !user.IsActive && user.SelfDeletedAt != nil
}

func NewAuthService(
	cfg *config.Config,
	userRepo repository.UserRepositoryInterface,
	roleRepo repository.RoleRepositoryInterface,
	userOrgRoleRepo repository.UserOrganizationRoleRepositoryInterface,
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface,
	systemRoleRepo repository.SystemRoleRepositoryInterface,
	userRoleRepo repository.UserSystemRoleRepositoryInterface,
	redisClient *redis.Client,
) *AuthService {
	return &AuthService{
		cfg:                cfg,
		userRepo:           userRepo,
		roleRepo:           roleRepo,
		userOrgRoleRepo:    userOrgRoleRepo,
		userSystemRoleRepo: userSystemRoleRepo,
		systemRoleRepo:     systemRoleRepo,
		userRoleRepo:       userRoleRepo,
		redisClient:        redisClient,
	}
}

func (s *AuthService) SetParentInvitationService(svc ParentInvitationServiceInterface) {
	s.parentInvitationSvc = svc
}

// SetTeacherMoneyReader inject nguồn số dư ví giảng viên cho DeleteAccount (QA8 T10, C22).
func (s *AuthService) SetTeacherMoneyReader(r TeacherMoneyReader) {
	s.teacherMoney = r
}

// ==================== LOGIN ATTEMPT TRACKING ====================
// Security: Prevents brute force attacks by locking accounts after too many failed attempts

const (
	maxLoginAttempts    = 5
	loginLockoutMinutes = 15
	loginWindowMinutes  = 5
)

func (s *AuthService) recordFailedLogin(ctx context.Context, email string) {
	attemptsKey := constants.KeyLoginAttempts(email)
	lockKey := constants.KeyLoginLocked(email)

	count, err := s.redisClient.Incr(ctx, attemptsKey).Result()
	if err != nil {
		log.Printf("[WARN] Failed to record login attempt for %s: %v", email, err)
		return
	}

	// Set expiry on first attempt
	if count == 1 {
		s.redisClient.Expire(ctx, attemptsKey, time.Duration(loginWindowMinutes)*time.Minute)
	}

	// Lock account if max attempts exceeded
	if int(count) >= maxLoginAttempts {
		s.redisClient.Set(ctx, lockKey, "1", time.Duration(loginLockoutMinutes)*time.Minute)
		log.Printf("[SECURITY] Account locked due to %d failed login attempts: %s", count, email)
	}
}

// clearFailedLogin removes failed attempt counter on successful login
func (s *AuthService) clearFailedLogin(ctx context.Context, email string) {
	attemptsKey := constants.KeyLoginAttempts(email)
	s.redisClient.Del(ctx, attemptsKey)
}

// PendingRegistration stores registration data temporarily in Redis
// Redis key: register:otp:{email}
// TTL: 5 minutes
// Security: OTP is stored as hash (SHA256 with email salt) to prevent plaintext exposure
type PendingRegistration struct {
	Email          string `json:"email"`
	PasswordHash   string `json:"password_hash"`
	UserName       string `json:"user_name"`
	FullName       string `json:"full_name,omitempty"`
	OTPHash        string `json:"otp_hash"` // Hashed OTP, not plaintext
	Attempts       int    `json:"attempts"` // OTP verification attempts
	CreatedAt      string `json:"created_at"`
	IsReactivation bool   `json:"is_reactivation,omitempty"`  // True if reactivating a deleted account
	ExistingUserID string `json:"existing_user_id,omitempty"` // UUID of existing user to reactivate
}

// registerOTPTTL: hạn của một đăng ký đang chờ OTP (cả lần gửi đầu và mỗi lần gửi lại).
const registerOTPTTL = 5 * time.Minute

func (s *AuthService) RequestRegister(ctx context.Context, req dto.RegisterRequestDto) error {
	// QA8 PG-01 (C18): email chuẩn hoá (trim + chữ thường) ngay từ đầu: khoá Redis, muối OTP và email lưu đều dùng bản này.
	req.Email = utils.NormalizeEmail(req.Email)
	existingUser, err := s.userRepo.FindUserByEmail(ctx, req.Email)
	if err != nil {
		return fmt.Errorf("failed to check email: %w", err)
	}

	// Check if email is already registered by an active user
	var isReactivation bool
	var existingUserID string
	if existingUser != nil {
		// HIGH-1 (review 261129): chỉ tài khoản do CHÍNH CHỦ xoá mới được tái kích hoạt. Trước đây mọi is_active=false
		// đều được coi là "đã xoá", nên tài khoản bị admin khoá tự mở khoá được bằng cách đăng ký lại với mật khẩu mới.
		// Tài khoản không hoạt động vì lý do khác trả cùng lỗi với email đang dùng (không mở đường đăng ký).
		if existingUser.IsActive || !isSelfDeactivated(existingUser) {
			return errors.New("email already registered")
		}
		// User đã xóa tài khoản → cho phép tái kích hoạt
		isReactivation = true
		existingUserID = existingUser.ID.String()
	}

	// QA8 PG-02 (C19): tên đăng nhập duy nhất không phân biệt hoa thường và không dùng tên dành riêng.
	// Tái kích hoạt được giữ lại đúng tên cũ của chính tài khoản đó.
	var ownUserName string
	if existingUser != nil {
		ownUserName = existingUser.UserName
	}
	if err := s.ensureUserNameAvailable(ctx, req.UserName, ownUserName); err != nil {
		return err
	}

	// ===== 5. Hash password =====
	passwordHash, err := utils.HashPassword(req.Password)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}
	otp, err := utils.GenerateOTP(6)
	if err != nil {
		return fmt.Errorf("failed to generate OTP: %w", err)
	}

	// Hash OTP before storing (security: prevent plaintext exposure if Redis is compromised)
	otpHash := utils.HashOTP(otp, req.Email)

	pendingData := PendingRegistration{
		Email:          req.Email,
		PasswordHash:   passwordHash,
		UserName:       req.UserName,
		FullName:       req.FullName,
		OTPHash:        otpHash,
		Attempts:       0,
		CreatedAt:      time.Now().Format(time.RFC3339),
		IsReactivation: isReactivation,
		ExistingUserID: existingUserID,
	}

	// ===== 8. Save to Redis with TTL (5 minutes) =====
	// Key format: register:otp:{email}
	pendingKey := constants.KeyRegisterOTP(req.Email)
	pendingBytes, err := json.Marshal(pendingData)
	if err != nil {
		return fmt.Errorf("failed to marshal pending data: %w", err)
	}

	if err := s.redisClient.Set(ctx, pendingKey, pendingBytes, registerOTPTTL).Err(); err != nil {
		return fmt.Errorf("failed to save pending registration: %w", err)
	}

	// ===== 9. Send OTP via email (ASYNC) =====
	// M-05: bọc bằng SafeGo — panic khi gửi mail (vd cấu hình SMTP thiếu) không được recover
	// trước đây có thể làm sập cả server.
	utils.SafeGo(func() {
		if err := sendRegisterOTPMail(s.cfg, req.Email, otp); err != nil {
			log.Printf("[WARN] Failed to send register OTP email to %s: %v", req.Email, err)
		}
	})

	return nil
}

func (s *AuthService) Register(ctx context.Context, req dto.VerifyOtpRequestDto) (*dto.RegisterResponseDto, error) {
	req.Email = utils.NormalizeEmail(req.Email)
	// ===== 2. Get pending registration from Redis =====
	pendingKey := constants.KeyRegisterOTP(req.Email)
	pendingData, err := s.redisClient.Get(ctx, pendingKey).Result()
	if err == redis.Nil {
		// QA6-PG-02 (C7): cùng sentinel với ResendRegisterOTP để handler trả 410 ERR_REGISTRATION_EXPIRED.
		return nil, ErrRegistrationNotPending
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get pending registration: %w", err)
	}

	var pending PendingRegistration
	if err := json.Unmarshal([]byte(pendingData), &pending); err != nil {
		return nil, fmt.Errorf("failed to parse pending registration: %w", err)
	}

	const maxOTPAttempts = 5
	if pending.Attempts >= maxOTPAttempts {
		// Delete pending registration to force user to request new OTP
		_ = s.redisClient.Del(ctx, pendingKey).Err()
		return nil, registerOTPRejected("too many failed attempts, please request a new OTP")
	}

	if !utils.VerifyOTP(req.OTP, pending.OTPHash, req.Email) {
		pending.Attempts++
		pendingBytes, _ := json.Marshal(pending)
		ttl, _ := s.redisClient.TTL(ctx, pendingKey).Result()
		if ttl > 0 {
			_ = s.redisClient.Set(ctx, pendingKey, pendingBytes, ttl).Err()
		}
		remaining := maxOTPAttempts - pending.Attempts
		return nil, registerOTPRejected(fmt.Sprintf("invalid OTP, %d attempts remaining", remaining))
	}

	var fullName *string
	if pending.FullName != "" {
		fullName = &pending.FullName
	}

	var user *model.User

	if pending.IsReactivation && pending.ExistingUserID != "" {
		// Tái kích hoạt tài khoản đã xóa
		existingID, err := uuid.Parse(pending.ExistingUserID)
		if err != nil {
			return nil, fmt.Errorf("invalid existing user ID: %w", err)
		}

		user, err = s.userRepo.FindUserByID(ctx, existingID)
		if err != nil {
			return nil, fmt.Errorf("failed to find existing user: %w", err)
		}
		if user == nil {
			return nil, errors.New("existing user not found")
		}
		// HIGH-1: kiểm lại lúc xác thực OTP: admin có thể khoá tài khoản trong 5 phút chờ OTP (hoặc đăng ký chờ được
		// tạo trước bản vá), nên không tin cờ IsReactivation đã lưu trong Redis.
		if !isSelfDeactivated(user) {
			_ = s.redisClient.Del(ctx, pendingKey).Err()
			return nil, errors.New("email already registered")
		}

		// QA8 M2: kiểm tra tên + ghi trong cùng transaction giữ khoá theo tên, để hai lần xác thực đồng thời không cùng lọt.
		ownName := user.UserName
		if err := s.userRepo.WithUserNameLock(ctx, pending.UserName, func(tx repository.UserRepositoryInterface) error {
			if err := ensureUserNameAvailableIn(ctx, tx, pending.UserName, ownName); err != nil {
				return err
			}
			user.PasswordHash = pending.PasswordHash
			user.UserName = pending.UserName
			user.FullName = fullName
			user.IsVerified = true
			user.IsActive = true
			user.SelfDeletedAt = nil // kích hoạt lại tài khoản đã tự xoá (Q9-PG-05)
			if err := tx.UpdateUser(ctx, user); err != nil {
				return fmt.Errorf("failed to reactivate user: %w", err)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	} else {
		// Hai người đăng ký cùng tên gần như đồng thời đều qua bước xin OTP: người xác thực sau gặp tên đã bị lấy (QA8 PG-02).
		// Kiểm tra + tạo nằm trong transaction giữ khoá theo tên (QA8 M2) nên hai lần xác thực đồng thời cũng không cùng lọt.
		user = &model.User{
			Email:        pending.Email,
			PasswordHash: pending.PasswordHash,
			UserName:     pending.UserName,
			FullName:     fullName,
			IsVerified:   true,
			IsActive:     true,
		}
		if err := s.userRepo.WithUserNameLock(ctx, pending.UserName, func(tx repository.UserRepositoryInterface) error {
			if err := ensureUserNameAvailableIn(ctx, tx, pending.UserName, ""); err != nil {
				return err
			}
			if err := tx.CreateUser(ctx, user); err != nil {
				return fmt.Errorf("failed to create user: %w", err)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}

	// Không gán role ở đây — role được tạo khi user gọi SelectRole lần đầu
	// Register/OAuth chỉ tạo user info, tách biệt với việc chọn role/profile

	_ = s.redisClient.Del(ctx, pendingKey).Err()

	// Link pending parent invitations to the newly created user
	if s.parentInvitationSvc != nil {
		_ = s.parentInvitationSvc.LinkInvitationToNewUser(ctx, user.Email, user.ID)
	}

	return &dto.RegisterResponseDto{
		ID:       user.ID.String(),
		Email:    user.Email,
		UserName: user.UserName,
		FullName: fullName,
	}, nil
}

// recordLastLogin ghi users.last_login_at = now ngay khi xác thực danh tính thành công
// (QA vòng 2, G4 — N-03: cột có sẵn nhưng không chỗ nào ghi, trang admin luôn hiện "—").
// Ghi ở bước xác thực chứ không ở bước chọn vai trò: user nhiều vai trò vẫn đã "đăng nhập"
// dù chưa chọn vai trò. Lỗi ghi chỉ log cảnh báo, KHÔNG chặn đăng nhập — đây là số liệu hiển thị
// cho admin, không đáng để khoá người dùng ngoài hệ thống khi DB chập chờn.
func (s *AuthService) recordLastLogin(ctx context.Context, userID uuid.UUID) {
	if err := s.userRepo.UpdateUserProfile(ctx, userID, map[string]interface{}{"last_login_at": time.Now()}); err != nil {
		log.Printf("[WARN] Không ghi được last_login_at cho user %s: %v", userID, err)
	}
}

// orgRoleDisplayName dựng display_name cho vai trò THEO TỔ CHỨC (dùng chung cho danh sách vai trò,
// SelectRole và SwitchRole). QA vòng 2 (G6, A-P3-2): trước đây luôn nối "%s - %s", nên tổ chức tên
// rỗng/khoảng trắng (tạo được trước khi G2 chặn) hiện thành "ORG_OWNER - " cụt. Tên tổ chức rỗng
// thì chỉ trả tên vai trò; nhãn tiếng Việt của mã vai trò do web dịch (SSOT ở lib/role-labels.ts).
func orgRoleDisplayName(roleName, orgName string) string {
	orgName = strings.TrimSpace(orgName)
	if orgName == "" {
		return roleName
	}
	return roleName + " - " + orgName
}

type PendingLogin struct {
	UserID       string              `json:"user_id"`
	DeviceInfo   dto.DeviceInfoDTO   `json:"device_info"`
	SystemRoles  []dto.SystemRoleDto `json:"system_roles"`
	SelectedRole *dto.SystemRoleDto  `json:"selected_role,omitempty"`
	CreatedAt    string              `json:"created_at"`
}

func (s *AuthService) Login(
	ctx context.Context,
	req dto.LoginRequestDto,
) (*dto.LoginResponseDto, error) {

	// ===== 1. Check if account is locked due to failed attempts =====
	req.Email = utils.NormalizeEmail(req.Email)
	lockKey := constants.KeyLoginLocked(req.Email)
	if locked, _ := s.redisClient.Exists(ctx, lockKey).Result(); locked > 0 {
		ttl, _ := s.redisClient.TTL(ctx, lockKey).Result()
		return nil, fmt.Errorf("account temporarily locked due to too many failed attempts, try again in %d minutes", int(ttl.Minutes())+1)
	}

	// ===== 2. Validate credentials =====
	user, err := s.userRepo.FindUserByEmail(ctx, req.Email)
	if err != nil {
		return nil, err
	}

	// Track failed login attempts
	if user == nil || !utils.CheckPassword(req.Password, user.PasswordHash) {
		s.recordFailedLogin(ctx, req.Email)
		return nil, errors.New("invalid email or password")
	}

	if !user.IsActive {
		// Phase 1 quản lý người dùng (2026-09-28): tái dùng sentinel ErrUserInactive đã có
		// (thay vì errors.New rời rạc) để Login và SwitchOrg (:871) cùng chung 1 lỗi handler
		// có thể errors.Is() — auth_handler.go giờ trả message + code riêng cho case này thay
		// vì hoà lẫn vào "Login failed" chung (không phân biệt được với sai mật khẩu ở FE).
		if isSelfDeactivated(user) {
			return nil, ErrAccountDeleted
		}
		return nil, ErrUserInactive
	}

	// ===== 3. Clear failed attempts on successful login =====
	s.clearFailedLogin(ctx, req.Email)

	_, err = uuid.Parse(req.DeviceInfo.DeviceID)
	if err != nil {
		return nil, errors.New("invalid device_id format")
	}
	s.recordLastLogin(ctx, user.ID)

	systemRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, user.ID, "active")
	if err != nil {
		log.Printf("[WARN] Failed to load system roles for user %s: %v", user.ID, err)
		systemRoles = []model.UserSystemRole{}
	}

	systemRoleDtos := make([]dto.SystemRoleDto, len(systemRoles))
	for i, sr := range systemRoles {
		systemRoleDtos[i] = dto.SystemRoleDto{
			ID:   sr.SystemRole.ID.String(),
			Name: sr.SystemRole.Name,
		}
	}

	// NEW: Build unified roles list (system + organization roles)
	unifiedRoles, err := s.buildUnifiedRoles(ctx, user.ID)
	if err != nil {
		log.Printf("[WARN] Failed to build unified roles for user %s: %v", user.ID, err)
		unifiedRoles = []dto.UnifiedRoleDto{}
	}

	// User có nhiều roles → chưa chọn role, trả session_token
	if len(unifiedRoles) > 1 {
		sessionToken := uuid.New().String()
		pending := PendingLogin{
			UserID:      user.ID.String(),
			DeviceInfo:  req.DeviceInfo,
			SystemRoles: systemRoleDtos,
			CreatedAt:   time.Now().Format(time.RFC3339),
		}
		pendingBytes, err := json.Marshal(pending)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal pending login: %w", err)
		}
		pendingKey := constants.KeyPendingLogin(sessionToken)
		if err := s.redisClient.Set(ctx, pendingKey, pendingBytes, 5*time.Minute).Err(); err != nil {
			return nil, fmt.Errorf("failed to save pending login: %w", err)
		}
		// trả về khi user có nhiều hơn 1 role để chọn, client sẽ gọi API chọn role tiếp theo
		return &dto.LoginResponseDto{
			Completed:    true,
			SessionToken: sessionToken,
			Roles:        unifiedRoles,
		}, nil
	}

	// User chưa có role nào → trả session_token + flag để FE redirect chọn role
	if len(unifiedRoles) == 0 {
		sessionToken := uuid.New().String()
		pending := PendingLogin{
			UserID:      user.ID.String(),
			DeviceInfo:  req.DeviceInfo,
			SystemRoles: systemRoleDtos,
			CreatedAt:   time.Now().Format(time.RFC3339),
		}
		pendingBytes, _ := json.Marshal(pending)
		pendingKey := constants.KeyPendingLogin(sessionToken)
		_ = s.redisClient.Set(ctx, pendingKey, pendingBytes, 10*time.Minute).Err()

		return &dto.LoginResponseDto{
			Completed:             false,
			SessionToken:          sessionToken,
			NeedsRoleRegistration: true,
			User:                  userPtr(userResponseFromModel(user)),
		}, nil
	}

	singleRole := unifiedRoles[0]
	result, err := s.completeLoginUnified(ctx, user, req.DeviceInfo, singleRole)
	if err != nil {
		return nil, err
	}

	// trả về khi user chỉ có 1 role duy nhất, auto-login luôn mà không cần chọn role nữa
	return &dto.LoginResponseDto{
		Completed:     true,
		Roles:         unifiedRoles,
		AccessToken:   result.AccessToken,
		RefreshToken:  result.RefreshToken,
		User:          &result.User,
		ActiveRole:    &singleRole,
		CurrentDevice: result.CurrentDevice,
	}, nil
}

func (s *AuthService) getUserOrgs(ctx context.Context, userID uuid.UUID) ([]dto.OrgContextDto, error) {
	userOrgRoles, err := s.userOrgRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	var orgs []dto.OrgContextDto
	for _, uor := range userOrgRoles {
		if uor.Organization == nil {
			continue
		}
		orgID := uor.OrganizationID.String()
		if seen[orgID] {
			continue
		}
		seen[orgID] = true
		orgs = append(orgs, dto.OrgContextDto{
			ID:   orgID,
			Name: uor.Organization.Name,
		})
	}
	return orgs, nil
}

func (s *AuthService) tryAutoSelectOrg(ctx context.Context, userID uuid.UUID) ([]dto.OrgContextDto, error) {
	orgs, err := s.getUserOrgs(ctx, userID)
	if err != nil {
		return nil, err
	}
	if len(orgs) == 0 {
		return nil, nil
	}
	return orgs, nil
}

// completeLogin tạo JWT tokens, lưu session vào Redis, trả SelectProfileResponseDto
func (s *AuthService) completeLogin(
	ctx context.Context,
	user *model.User,
	deviceInfo dto.DeviceInfoDTO,
	activeRole dto.SystemRoleDto,
	activeOrg *dto.OrgContextDto,
) (*dto.SelectRoleResponseDto, error) {

	deviceID, _ := uuid.Parse(deviceInfo.DeviceID)

	userVersionKey := constants.KeyUserVersion(user.ID.String())
	userVersion := int64(1)
	userVerStr, err := s.redisClient.Get(ctx, userVersionKey).Result()
	if err == nil {
		userVersion, _ = strconv.ParseInt(userVerStr, 10, 64)
	} else if err == redis.Nil {
		_ = s.redisClient.Set(ctx, userVersionKey, userVersion, 0).Err()
	}

	var activeOrgID *uuid.UUID
	if activeOrg != nil {
		parsed, _ := uuid.Parse(activeOrg.ID)
		activeOrgID = &parsed
	}

	accessToken, refreshToken, err := utils.GenerateTokens(s.cfg, user.ID, deviceID, activeRole.Name, activeOrgID, userVersion)
	if err != nil {
		return nil, err
	}

	refreshKey := constants.KeyRefresh(user.ID.String())
	if err := s.redisClient.HSet(ctx, refreshKey, deviceID.String(), refreshToken).Err(); err != nil {
		return nil, err
	}
	s.redisClient.Expire(ctx, refreshKey, s.cfg.JWTRefreshExpiration)

	type deviceSession struct {
		DeviceID   uuid.UUID `json:"device_id"`
		DeviceName string    `json:"device_name"`
		UserAgent  string    `json:"user_agent"`
		LoggedInAt string    `json:"logged_in_at"`
	}
	sessionKey := constants.KeySession(user.ID.String())
	sessionPayload := deviceSession{
		DeviceID:   deviceID,
		DeviceName: deviceInfo.DeviceName,
		UserAgent:  deviceInfo.UserAgent,
		LoggedInAt: time.Now().Format(time.RFC3339),
	}
	sessionBytes, err := json.Marshal(sessionPayload)
	if err != nil {
		return nil, err
	}
	if err := s.redisClient.HSet(ctx, sessionKey, deviceID.String(), sessionBytes).Err(); err != nil {
		return nil, err
	}

	return &dto.SelectRoleResponseDto{
		Completed:    true,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		User:         userResponseFromModel(user),
		ActiveRole: dto.UnifiedRoleDto{
			ID:          activeRole.ID,
			Type:        "system",
			RoleName:    activeRole.Name,
			DisplayName: activeRole.Name,
		},
		ActiveOrg: activeOrg,
		CurrentDevice: &dto.DeviceSessionDto{
			DeviceID:   deviceID.String(),
			DeviceName: deviceInfo.DeviceName,
			UserAgent:  deviceInfo.UserAgent,
			LoggedInAt: time.Now().Format(time.RFC3339),
		},
	}, nil
}

// finishLoginWithOrgCheck kiểm tra org context sau khi đã chọn role.
// 0 org → hoàn tất login (active_org=null). 1+ org → yêu cầu chọn org (hoặc "Độc lập").
func (s *AuthService) finishLoginWithOrgCheck(
	ctx context.Context,
	user *model.User,
	deviceInfo dto.DeviceInfoDTO,
	selectedRole dto.SystemRoleDto,
	allRoles []dto.SystemRoleDto,
) (*dto.LoginResponseDto, error) {
	orgs, err := s.tryAutoSelectOrg(ctx, user.ID)
	if err != nil {
		log.Printf("[WARN] Failed to check orgs for user %s: %v", user.ID, err)
	}

	// Convert SystemRoleDto to UnifiedRoleDto for new flow
	activeRoleUnified := dto.UnifiedRoleDto{
		ID:          selectedRole.ID,
		Type:        "system",
		RoleName:    selectedRole.Name,
		DisplayName: selectedRole.Name,
	}

	// User thuộc 1+ org → yêu cầu chọn (org hoặc "Độc lập") - DEPRECATED flow
	if len(orgs) > 0 {
		sessionToken := uuid.New().String()
		pending := PendingLogin{
			UserID:       user.ID.String(),
			DeviceInfo:   deviceInfo,
			SystemRoles:  allRoles,
			SelectedRole: &selectedRole,
			CreatedAt:    time.Now().Format(time.RFC3339),
		}
		pendingBytes, _ := json.Marshal(pending)
		pendingKey := constants.KeyPendingLogin(sessionToken)
		if err := s.redisClient.Set(ctx, pendingKey, pendingBytes, 5*time.Minute).Err(); err != nil {
			return nil, fmt.Errorf("failed to save pending login: %w", err)
		}
		return &dto.LoginResponseDto{
			Completed:            false,
			SessionToken:         sessionToken,
			RequiresOrgSelection: true,
			Organizations:        orgs,
			ActiveRole:           &activeRoleUnified,
		}, nil
	}

	// 0 org → hoàn tất ngay với active_org=null
	result, err := s.completeLogin(ctx, user, deviceInfo, selectedRole, nil)
	if err != nil {
		return nil, err
	}
	entryCtx := s.determineEntryContext(allRoles)
	return &dto.LoginResponseDto{
		Completed:     true,
		AccessToken:   result.AccessToken,
		RefreshToken:  result.RefreshToken,
		User:          &result.User,
		ActiveRole:    &activeRoleUnified,
		EntryContext:  entryCtx,
		CurrentDevice: result.CurrentDevice,
	}, nil
}

func (s *AuthService) SelectProfile(ctx context.Context, req dto.SelectProfileRequestDto) (*dto.SelectRoleResponseDto, error) {
	pendingKey := constants.KeyPendingLogin(req.SessionToken)
	pendingData, err := s.redisClient.Get(ctx, pendingKey).Result()
	if err == redis.Nil {
		return nil, errors.New("session expired or invalid, please login again")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get pending login: %w", err)
	}

	var pending PendingLogin
	if err := json.Unmarshal([]byte(pendingData), &pending); err != nil {
		return nil, fmt.Errorf("failed to parse pending login: %w", err)
	}

	var selectedRole *dto.SystemRoleDto
	for _, role := range pending.SystemRoles {
		if role.ID == req.SystemRoleID {
			selectedRole = &role
			break
		}
	}
	if selectedRole == nil {
		return nil, errors.New("invalid system_role_id: user does not have this role")
	}

	userID, _ := uuid.Parse(pending.UserID)
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, errors.New("user not found")
	}

	// Kiểm tra org context
	orgs, err := s.tryAutoSelectOrg(ctx, userID)
	if err != nil {
		log.Printf("[WARN] Failed to check orgs for user %s: %v", userID, err)
	}

	if len(orgs) > 0 {
		// Có org → cập nhật pending với role đã chọn, yêu cầu chọn org (hoặc "Độc lập")
		pending.SelectedRole = selectedRole
		pendingBytes, _ := json.Marshal(pending)
		_ = s.redisClient.Set(ctx, pendingKey, pendingBytes, 5*time.Minute).Err()

		return &dto.SelectRoleResponseDto{
			Completed:            false,
			SessionToken:         req.SessionToken,
			RequiresOrgSelection: true,
			Organizations:        orgs,
			ActiveRole: dto.UnifiedRoleDto{
				ID:          selectedRole.ID,
				Type:        "system",
				RoleName:    selectedRole.Name,
				DisplayName: selectedRole.Name,
			},
		}, nil
	}

	// 0 org → hoàn tất với active_org=null
	result, err := s.completeLogin(ctx, user, pending.DeviceInfo, *selectedRole, nil)
	if err != nil {
		return nil, err
	}
	result.EntryContext = s.determineEntryContext(pending.SystemRoles)
	_ = s.redisClient.Del(ctx, pendingKey).Err()
	return result, nil
}

func (s *AuthService) SwitchProfile(ctx context.Context, userID uuid.UUID, deviceID uuid.UUID, req dto.SwitchProfileRequestDto) (*dto.SelectRoleResponseDto, error) {
	roleID, err := uuid.Parse(req.ProfileID)
	if err != nil {
		return nil, errors.New("invalid profile_id format")
	}

	userSystemRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, fmt.Errorf("failed to load system roles: %w", err)
	}

	var selectedRole *dto.SystemRoleDto
	allRoles := make([]dto.SystemRoleDto, len(userSystemRoles))
	for i, sr := range userSystemRoles {
		allRoles[i] = dto.SystemRoleDto{
			ID:   sr.SystemRole.ID.String(),
			Name: sr.SystemRole.Name,
		}
		if sr.SystemRole.ID == roleID {
			selectedRole = &allRoles[i]
		}
	}
	if selectedRole == nil {
		return nil, errors.New("user does not have this system role")
	}

	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, errors.New("user not found")
	}

	deviceInfo := dto.DeviceInfoDTO{DeviceID: deviceID.String()}
	sessionKey := constants.KeySession(userID.String())
	sessionData, err := s.redisClient.HGet(ctx, sessionKey, deviceID.String()).Result()
	if err == nil {
		var sess struct {
			DeviceName string `json:"device_name"`
			UserAgent  string `json:"user_agent"`
		}
		if json.Unmarshal([]byte(sessionData), &sess) == nil {
			deviceInfo.DeviceName = sess.DeviceName
			deviceInfo.UserAgent = sess.UserAgent
		}
	}

	// Khi switch role → check org
	orgs, _ := s.tryAutoSelectOrg(ctx, userID)
	if len(orgs) > 0 {
		// Có org → trả danh sách để FE chọn org hoặc "Độc lập", gọi switch-org
		return &dto.SelectRoleResponseDto{
			Completed:            false,
			RequiresOrgSelection: true,
			Organizations:        orgs,
			ActiveRole: dto.UnifiedRoleDto{
				ID:          selectedRole.ID,
				Type:        "system",
				RoleName:    selectedRole.Name,
				DisplayName: selectedRole.Name,
			},
		}, nil
	}

	// 0 org → hoàn tất với active_org=null
	result, err := s.completeLogin(ctx, user, deviceInfo, *selectedRole, nil)
	if err != nil {
		return nil, err
	}
	result.EntryContext = s.determineEntryContext(allRoles)
	return result, nil
}

// SelectOrg đổi tổ chức đang hoạt động khi user ĐÃ đăng nhập (access token), giữ nguyên role.
// organization_id rỗng = chuyển về chế độ "Độc lập" (active_org=null).
//
// BLOCKER-1 (review 260915): bản cũ đọc pending key của luồng đăng nhập và đòi
// pending.SelectedRole != nil — nhưng SelectRole luôn hoàn tất login rồi XOÁ pending key nên
// route không bao giờ tới được. Endpoint nay lấy danh tính từ access token (user_id/device_id/
// active_role do AuthMiddleware set vào Locals), xác thực membership qua getUserOrgs rồi cấp lại
// token mang active_org mới — không phụ thuộc pending key nữa.
//
// Dùng lại nguyên vẹn logic đổi org đã có ở SwitchOrg (trước đây không có route nào gọi): giữ
// role đang hoạt động, nạp lại thông tin thiết bị từ session, cấp token qua completeLogin.
// SwitchOrg đổi org theo (userID, deviceID) nên hai lối vào dùng chung một đường ghi — không
// nhân bản logic.
func (s *AuthService) SelectOrg(ctx context.Context, userID uuid.UUID, deviceID uuid.UUID, activeRole string, req dto.SelectOrgRequestDto) (*dto.SelectRoleResponseDto, error) {
	return s.SwitchOrg(ctx, userID, deviceID, activeRole, dto.SwitchOrgRequestDto{
		OrganizationID: req.OrganizationID,
	})
}

// SwitchOrg đổi org khi đã đăng nhập (giữ nguyên role).
// organization_id rỗng = chuyển về chế độ "Độc lập" (active_org=null).
func (s *AuthService) SwitchOrg(ctx context.Context, userID uuid.UUID, deviceID uuid.UUID, activeRole string, req dto.SwitchOrgRequestDto) (*dto.SelectRoleResponseDto, error) {
	var selectedOrg *dto.OrgContextDto

	if req.OrganizationID != "" {
		orgID, err := uuid.Parse(req.OrganizationID)
		if err != nil {
			return nil, ErrInvalidOrgIDFormat
		}

		orgs, err := s.getUserOrgs(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("failed to load organizations: %w", err)
		}

		for _, org := range orgs {
			parsed, _ := uuid.Parse(org.ID)
			if parsed == orgID {
				selectedOrg = &org
				break
			}
		}
		if selectedOrg == nil {
			return nil, ErrOrgNotBelongToUser
		}
	}

	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, ErrUserNotFound
	}
	// N6 (review vong 2, 260915): Login (:369) kiem user.IsActive truoc khi cap token, nhung
	// SwitchOrg thi khong — tai khoan vua bi vo hieu hoa (con giu access token cu) van gia han
	// them duoc mot vong refresh 7 ngay qua route nay.
	if !user.IsActive {
		return nil, ErrUserInactive
	}

	// Lấy tất cả system roles
	userSystemRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, fmt.Errorf("failed to load system roles: %w", err)
	}

	var currentRole dto.SystemRoleDto
	allRoles := make([]dto.SystemRoleDto, len(userSystemRoles))
	for i, sr := range userSystemRoles {
		allRoles[i] = dto.SystemRoleDto{
			ID:   sr.SystemRole.ID.String(),
			Name: sr.SystemRole.Name,
		}
		if sr.SystemRole.Name == activeRole {
			currentRole = allRoles[i]
		}
	}
	// N2 (review vong 2, 260915): activeRole trong token co the la mot ORG role (dat qua
	// switch-role voi role_type=organization) hoac mot system role vua bi thu hoi — vong lap
	// tren chi so voi SYSTEM role nen se khong khop gi ca trong hai truong hop do. Truoc day
	// currentRole giu nguyen zero value va completeLogin sinh token voi active_role="" mot cach
	// IM LANG (khong loi, khong log) — trai nguyen tac "loi thay vi fallback im lang". Tra loi
	// tuong minh thay vi tiep tuc voi mot role rong: client phai goi lai switch-role de chon lai
	// role truoc khi doi org.
	if currentRole.Name == "" {
		return nil, ErrActiveRoleNotResolvable
	}

	deviceInfo := dto.DeviceInfoDTO{DeviceID: deviceID.String()}
	sessionKey := constants.KeySession(userID.String())
	sessionData, err := s.redisClient.HGet(ctx, sessionKey, deviceID.String()).Result()
	if err == nil {
		var sess struct {
			DeviceName string `json:"device_name"`
			UserAgent  string `json:"user_agent"`
		}
		if json.Unmarshal([]byte(sessionData), &sess) == nil {
			deviceInfo.DeviceName = sess.DeviceName
			deviceInfo.UserAgent = sess.UserAgent
		}
	}

	result, err := s.completeLogin(ctx, user, deviceInfo, currentRole, selectedOrg)
	if err != nil {
		return nil, err
	}
	result.EntryContext = s.determineEntryContext(allRoles)
	return result, nil
}

func (s *AuthService) Logout(ctx context.Context, userId, deviceId uuid.UUID) error {

	// 1. Remove refresh token of this device
	refreshKey := constants.KeyRefresh(userId.String())
	if err := s.redisClient.HDel(ctx, refreshKey, deviceId.String()).Err(); err != nil {
		return err
	}

	// 2. Remove device session
	sessionKey := constants.KeySession(userId.String())
	if err := s.redisClient.HDel(ctx, sessionKey, deviceId.String()).Err(); err != nil {
		return err
	}

	return nil
}

func (s *AuthService) LogoutAllDevice(ctx context.Context, userId uuid.UUID) error {
	return s.revokeAllSessions(ctx, userId)
}

func (s *AuthService) RefreshToken(ctx context.Context, oldRefreshToken string) (*dto.RefreshTokenResponseDto, error) {

	// ===== 1. Parse old refresh token =====
	claims, err := utils.ParseToken(s.cfg, oldRefreshToken)
	if err != nil {
		return nil, errors.New("invalid or expired refresh token")
	}
	// H-03: từ chối access token bị dùng để refresh (chỉ chấp nhận đúng refresh token).
	if claims.TokenType != utils.TokenTypeRefresh {
		return nil, errors.New("invalid token type: expected refresh token")
	}

	// ===== 2. Check user_version (for logout all) =====
	userVersionKey := constants.KeyUserVersion(claims.UserID.String())
	userVerStr, err := s.redisClient.Get(ctx, userVersionKey).Result()
	if err == redis.Nil {
		return nil, errors.New("user session not found - please login again")
	}
	if err != nil {
		return nil, err
	}

	currentUserVersion, _ := strconv.ParseInt(userVerStr, 10, 64)
	roleChanged := false
	if currentUserVersion != claims.UserVersion {
		// Phase 3 (quyết định #6): lệch version vì admin vừa ĐỔI VAI TRÒ (duyệt hồ sơ giáo
		// viên) thì vẫn cho refresh — xem auth_service_role_refresh.go. Mọi lý do bump khác
		// (đăng xuất mọi nơi, khoá tài khoản, đổi mật khẩu) vẫn bị từ chối như cũ.
		ok, err := s.isRoleChangeRefresh(ctx, claims.UserID, claims.UserVersion, currentUserVersion)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("all sessions revoked - please login again")
		}
		roleChanged = true
	}

	// ===== 3. Check if refresh token exists in Redis (Using HGET) =====
	// Key used in Login: auth:refresh:{userID}
	refreshTokenKey := constants.KeyRefresh(claims.UserID.String())
	storedToken, err := s.redisClient.HGet(ctx, refreshTokenKey, claims.DeviceID.String()).Result()
	if err == redis.Nil {
		return nil, errors.New("refresh token not found - please login again")
	}
	if err != nil {
		return nil, err
	}

	// ===== 4. Verify token matches =====
	if storedToken != oldRefreshToken {
		return nil, errors.New("refresh token mismatch - please login again")
	}

	// ===== 5. Generate new tokens (with same userVersion) =====
	var roleChangeResult *dto.RefreshTokenResponseDto
	var newAccessToken, newRefreshToken string
	if roleChanged {
		roleChangeResult, err = s.refreshTokensAfterRoleChange(ctx, claims, currentUserVersion)
		if err != nil {
			return nil, err
		}
		newAccessToken, newRefreshToken = roleChangeResult.AccessToken, roleChangeResult.RefreshToken
	} else {
		newAccessToken, newRefreshToken, err = utils.GenerateTokens(s.cfg, claims.UserID, claims.DeviceID, claims.ActiveRole, claims.ActiveOrgID, currentUserVersion)
		if err != nil {
			return nil, err
		}
	}

	// ===== 6. Update refresh token in Redis (Using HSET) =====
	if err := s.redisClient.HSet(ctx, refreshTokenKey, claims.DeviceID.String(), newRefreshToken).Err(); err != nil {
		return nil, err
	}
	// Extend TTL for the user's session
	s.redisClient.Expire(ctx, refreshTokenKey, s.cfg.JWTRefreshExpiration)

	if roleChangeResult != nil {
		return roleChangeResult, nil
	}
	return &dto.RefreshTokenResponseDto{
		AccessToken:  newAccessToken,
		RefreshToken: newRefreshToken,
	}, nil
}

func (s *AuthService) GetMe(ctx context.Context, userID uuid.UUID) (*dto.UserResponseDto, error) {
	out, err := s.getMeCached(ctx, userID)
	if err != nil {
		return nil, err
	}
	// Trạng thái khoá ngày sinh đổi theo liên kết phụ huynh (luồng khác, không xoá cache này), nên luôn
	// tính lại. Lỗi đọc thì coi như không khoá: server vẫn chặn ở UpdateMe.
	locked, lerr := s.hasActiveParentLink(ctx, userID)
	out.DateOfBirthLocked = lerr == nil && locked
	return out, nil
}

func (s *AuthService) getMeCached(ctx context.Context, userID uuid.UUID) (*dto.UserResponseDto, error) {
	userCacheKey := constants.KeyUserCache(userID.String())

	// ===== 1. Check Redis cache first (if redis is available) =====
	if s.redisClient != nil {
		cachedUser, err := s.redisClient.Get(ctx, userCacheKey).Result()
		if err == nil {
			// Found in cache → unmarshal and return
			var userResponse dto.UserResponseDto
			if err := json.Unmarshal([]byte(cachedUser), &userResponse); err == nil && userResponse.HasPassword != nil {
				return &userResponse, nil
			}
			// If unmarshal fails, continue to fetch from database
		} else if err != redis.Nil {
			// Log Redis error but continue to database (graceful degradation)
			// Don't return error - fallback to database
		}
	}

	// ===== 2. Not in cache → fetch from database =====
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return nil, err
	}

	if user == nil {
		return nil, errors.New("user not found")
	}

	// // ===== 3. Build response =====
	// status := "inactive"
	// if user.IsActive {
	// 	status = "active"
	// }

	built := userResponseFromModel(user)
	userResponse := &built

	// ===== 4. Cache response in Redis (if available) =====
	if s.redisClient != nil {
		userBytes, err := json.Marshal(userResponse)
		if err == nil {
			cacheTTL := 30 * time.Minute
			_ = s.redisClient.Set(ctx, userCacheKey, userBytes, cacheTTL).Err()
		}
	}

	return userResponse, nil
}

// GetMyProfile trả về full profile: user info + system roles + organizations + active context
func (s *AuthService) GetMyProfile(ctx context.Context, userID uuid.UUID, activeRole string, activeOrgID *uuid.UUID) (*dto.MyProfileResponseDto, error) {
	// 1. Get user info
	userDto, err := s.GetMe(ctx, userID)
	if err != nil {
		return nil, err
	}

	// 2. Get system roles
	systemRoles, err := s.GetMySystemRoles(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get system roles: %w", err)
	}

	// 3. Get organizations
	orgs, err := s.getUserOrgs(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get organizations: %w", err)
	}

	// Convert OrgContextDto to MyOrganizationDto
	orgDtos := make([]dto.MyOrganizationDto, len(orgs))
	for i, org := range orgs {
		orgDtos[i] = dto.MyOrganizationDto{
			ID:   org.ID,
			Name: org.Name,
		}
	}

	var activeRoleDto *dto.SystemRoleDto
	for _, sr := range systemRoles {
		if sr.Name == activeRole {
			r := sr
			activeRoleDto = &r
			break
		}
	}

	var activeOrgDto *dto.OrgContextDto
	if activeOrgID != nil {
		for _, org := range orgs {
			if org.ID == activeOrgID.String() {
				o := org
				activeOrgDto = &o
				break
			}
		}
	}

	return &dto.MyProfileResponseDto{
		User:          *userDto,
		SystemRoles:   systemRoles,
		Organizations: orgDtos,
		ActiveRole:    activeRoleDto,
		ActiveOrg:     activeOrgDto,
	}, nil
}

// GetMySystemRoles trả về danh sách system roles của user
func (s *AuthService) GetMySystemRoles(ctx context.Context, userID uuid.UUID) ([]dto.SystemRoleDto, error) {
	roles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, err
	}

	roleDtos := make([]dto.SystemRoleDto, len(roles))
	for i, sr := range roles {
		roleDtos[i] = dto.SystemRoleDto{
			ID:   sr.SystemRole.ID.String(),
			Name: sr.SystemRole.Name,
		}
	}
	return roleDtos, nil
}

func (s *AuthService) UpdateMe(ctx context.Context, userID uuid.UUID, req dto.UpdateMeRequestDto) (*dto.UserResponseDto, error) {
	// ===== 1. Build updates map (only non-nil fields) =====
	updates := make(map[string]interface{})

	currentUserName := ""
	if req.Username != nil {
		// QA8 PG-02 (C19): tên mới không được trùng (không phân biệt hoa thường) hay dành riêng; giữ nguyên tên hiện tại thì qua.
		current, err := s.userRepo.FindUserByID(ctx, userID)
		if err != nil {
			return nil, fmt.Errorf("failed to get user: %w", err)
		}
		if current == nil {
			return nil, errors.New("user not found")
		}
		currentUserName = current.UserName
		updates["user_name"] = *req.Username
	}

	if req.FullName != nil {
		updates["full_name"] = *req.FullName
	}

	if req.Phone != nil {
		updates["phone"] = *req.Phone
	}
	// Xoá SĐT: ghi NULL (cột nullable) chứ không ghi "" để không lẫn với số rỗng khi tra cứu theo SĐT.
	if req.PhoneCleared {
		updates["phone"] = nil
	}

	if req.Bio != nil {
		updates["bio"] = *req.Bio
	}

	if req.AvatarURL != nil {
		updates["avatar_url"] = *req.AvatarURL
	}

	if req.DateOfBirth != nil {
		// Parse date string to time.Time
		dob, err := time.Parse("2006-01-02", *req.DateOfBirth)
		if err != nil {
			return nil, errors.New("invalid date_of_birth format, expected YYYY-MM-DD")
		}
		changed, err := s.dateOfBirthChanges(ctx, userID, dob)
		if err != nil {
			return nil, err
		}
		if changed {
			if locked, err := s.hasActiveParentLink(ctx, userID); err != nil {
				return nil, fmt.Errorf("failed to check parent links: %w", err)
			} else if locked {
				return nil, errDateOfBirthLocked
			}
			updates["date_of_birth"] = dob
		}
	}

	// ===== 2. Check if there's anything to update =====
	if len(updates) == 0 {
		// Chỉ gửi lại đúng ngày sinh cũ: không có gì để ghi nhưng không phải lỗi.
		if req.DateOfBirth != nil {
			return s.GetMe(ctx, userID)
		}
		return nil, errors.New("no fields to update")
	}

	// ===== 3. Update in database =====
	// QA8 M2: đổi tên thì kiểm tra + ghi trong transaction giữ khoá theo tên mới (hai PUT đồng thời không cùng lọt).
	if req.Username != nil {
		if err := s.userRepo.WithUserNameLock(ctx, *req.Username, func(tx repository.UserRepositoryInterface) error {
			if err := ensureUserNameAvailableIn(ctx, tx, *req.Username, currentUserName); err != nil {
				return err
			}
			if err := tx.UpdateUserProfile(ctx, userID, updates); err != nil {
				return fmt.Errorf("failed to update profile: %w", err)
			}
			return nil
		}); err != nil {
			return nil, err
		}
	} else if err := s.userRepo.UpdateUserProfile(ctx, userID, updates); err != nil {
		return nil, fmt.Errorf("failed to update profile: %w", err)
	}

	// ===== 4. Invalidate cache (graceful - ignore errors) =====
	if s.redisClient != nil {
		userCacheKey := constants.KeyUserCache(userID.String())
		_ = s.redisClient.Del(ctx, userCacheKey).Err()
	}

	// ===== 5. Fetch and return updated user =====
	return s.GetMe(ctx, userID)
}

func (s *AuthService) ChangePassword(ctx context.Context, userID uuid.UUID, req dto.ChangePasswordRequestDto) error {
	// ===== 1. Validate: Get user from database =====
	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to get user: %w", err)
	}
	if user == nil {
		return errors.New("user not found")
	}

	// ===== 2. Validate: Check old password =====
	if !utils.CheckPassword(req.OldPassword, user.PasswordHash) {
		return errors.New("incorrect current password")
	}

	// ===== 3. Update: Hash and save new password =====
	newPasswordHash, err := utils.HashPassword(req.NewPassword)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	if err := s.userRepo.UpdatePasswordHash(ctx, userID, newPasswordHash); err != nil {
		return fmt.Errorf("failed to update password: %w", err)
	}

	// ===== 4. Cache: Invalidate user cache =====
	if s.redisClient != nil {
		userCacheKey := constants.KeyUserCache(userID.String())
		_ = s.redisClient.Del(ctx, userCacheKey).Err() // Ignore error - cache miss is acceptable
	}

	// ===== 5. Revoke sessions (optional - based on FE flag) =====
	if req.RevokeOthers {
		if err := s.revokeAllSessions(ctx, userID); err != nil {
			return fmt.Errorf("failed to revoke sessions: %w", err)
		}
	}

	return nil
}

// RevokeAllSessions — export công khai của revokeAllSessions (Phase 1 quản lý người dùng,
// 2026-09-28): UserAdminService tái dùng NGUYÊN logic INCR/DEL Redis này khi khoá tài khoản,
// không viết lại lần 2 (đã ghi rõ trong contract phase-01-user-management.md).
func (s *AuthService) RevokeAllSessions(ctx context.Context, userID uuid.UUID) error {
	return s.revokeAllSessions(ctx, userID)
}

// revokeAllSessions invalidates all tokens and clears all device sessions for a user.
// Used when: change password with revoke_others=true, security breach, etc.
func (s *AuthService) revokeAllSessions(ctx context.Context, userID uuid.UUID) error {
	if s.redisClient == nil {
		return nil
	}

	// 1. INCR user_version → all access tokens become invalid immediately
	userVersionKey := constants.KeyUserVersion(userID.String())
	if err := s.redisClient.Incr(ctx, userVersionKey).Err(); err != nil {
		return err
	}

	// 2. DEL auth:refresh:{userId} → remove all refresh tokens (HASH)
	refreshKey := constants.KeyRefresh(userID.String())
	_ = s.redisClient.Del(ctx, refreshKey).Err()

	// 3. DEL auth:session:{userId} → remove all device sessions (HASH)
	sessionKey := constants.KeySession(userID.String())
	_ = s.redisClient.Del(ctx, sessionKey).Err()

	return nil
}

// determineEntryContext xác định context điều hướng dựa trên system roles
func (s *AuthService) determineEntryContext(systemRoles []dto.SystemRoleDto) *dto.EntryContext {
	if len(systemRoles) == 0 {
		return nil
	}

	// Priority mapping: ORG_OWNER > PARENT > TEACHER > STUDENT
	priorityMap := map[string]int{
		"ORG_OWNER": 4,
		"PARENT":    3,
		"TEACHER":   2,
		"STUDENT":   1,
	}

	var primaryRole string
	maxPriority := 0

	for _, role := range systemRoles {
		if p, ok := priorityMap[role.Name]; ok && p > maxPriority {
			maxPriority = p
			primaryRole = role.Name
		}
	}

	if primaryRole == "" {
		primaryRole = systemRoles[0].Name
	}

	ctx := &dto.EntryContext{PrimaryRole: primaryRole}

	switch primaryRole {
	case "PARENT":
		ctx.RequiresSetup = true
		ctx.SetupEndpoint = "/me/children"
	case "ORG_OWNER":
		ctx.RequiresSetup = true
		ctx.SetupEndpoint = "/me/organizations"
	default:
		ctx.RequiresSetup = false
	}

	return ctx
}

// PasswordResetOTP represents the OTP data stored in Redis
// PasswordResetOTP stores password reset data in Redis
// Security: OTP is stored as hash to prevent plaintext exposure
type PasswordResetOTP struct {
	OTPHash   string `json:"otp_hash"` // SHA256 hash of OTP with email salt
	Email     string `json:"email"`    // Email used as salt for hashing
	Attempt   int    `json:"attempt"`
	ExpiredAt int64  `json:"expired_at"`
}

const (
	maxPasswordResetAttempts = 5
	otpTTL                   = 5 * time.Minute
)

func (s *AuthService) RequestPasswordReset(ctx context.Context, email string) error {
	email = utils.NormalizeEmail(email)
	// ===== 1. Find user by email (don't reveal if user exists) =====
	user, err := s.userRepo.FindUserByEmail(ctx, email)
	if err != nil {
		// Log error internally but return generic message
		return nil // Don't reveal if email exists
	}

	// If user not found or inactive, return nil (don't reveal)
	if user == nil || !user.IsActive {
		return nil
	}

	// ===== 2. Generate 6-digit OTP =====
	otp, err := utils.GenerateOTP(6)
	if err != nil {
		return errors.New("failed to generate OTP")
	}

	// Hash OTP before storing (security: prevent plaintext exposure)
	otpHash := utils.HashOTP(otp, email)

	// ===== 5. Store hashed OTP in Redis =====
	otpKey := constants.KeyPasswordReset(user.ID.String())
	otpData := PasswordResetOTP{
		OTPHash:   otpHash,
		Email:     email,
		Attempt:   0,
		ExpiredAt: time.Now().Add(otpTTL).Unix(),
	}

	otpBytes, err := json.Marshal(otpData)
	if err != nil {
		return errors.New("failed to create OTP data")
	}

	// Overwrites any existing OTP for this user
	if err := s.redisClient.Set(ctx, otpKey, otpBytes, otpTTL).Err(); err != nil {
		return errors.New("failed to store OTP")
	}

	// ===== 6. Send OTP via email (ASYNC) =====
	// M-05: bọc bằng SafeGo — xem giải thích ở RequestRegister.
	utils.SafeGo(func() {
		if err := utils.SendResetPasswordOTP(s.cfg, email, otp); err != nil {
			log.Printf("[WARN] Failed to send password reset email to %s: %v", email, err)
		}
	})

	return nil
}

func (s *AuthService) ResetPassword(ctx context.Context, req dto.ResetPasswordRequestDto) error {
	req.Email = utils.NormalizeEmail(req.Email)
	// ===== 1. Find user by email =====
	user, err := s.userRepo.FindUserByEmail(ctx, req.Email)
	if err != nil {
		return errors.New("invalid request")
	}
	if user == nil {
		return errors.New("invalid request")
	}

	// ===== 2. Get OTP from Redis =====
	otpKey := constants.KeyPasswordReset(user.ID.String())
	otpBytes, err := s.redisClient.Get(ctx, otpKey).Result()
	if err == redis.Nil {
		return errors.New("OTP not found or expired")
	}
	if err != nil {
		return errors.New("failed to verify OTP")
	}

	var otpData PasswordResetOTP
	if err := json.Unmarshal([]byte(otpBytes), &otpData); err != nil {
		return errors.New("invalid OTP data")
	}

	// ===== 3. Check if OTP expired =====
	if time.Now().Unix() > otpData.ExpiredAt {
		_ = s.redisClient.Del(ctx, otpKey).Err()
		return errors.New("OTP has expired")
	}

	// ===== 4. Check attempt limit =====
	if otpData.Attempt >= maxPasswordResetAttempts {
		_ = s.redisClient.Del(ctx, otpKey).Err()
		return errors.New("too many failed attempts, please request a new OTP")
	}

	// ===== 5. Verify OTP using constant-time comparison =====
	if !utils.VerifyOTP(req.Otp, otpData.OTPHash, otpData.Email) {
		// Increment attempt count
		otpData.Attempt++

		if otpData.Attempt >= maxPasswordResetAttempts {
			// Max attempts reached - delete OTP
			_ = s.redisClient.Del(ctx, otpKey).Err()
			return errors.New("too many failed attempts, please request a new OTP")
		}

		// Update attempt count in Redis
		updatedBytes, _ := json.Marshal(otpData)
		remainingTTL := time.Until(time.Unix(otpData.ExpiredAt, 0))
		_ = s.redisClient.Set(ctx, otpKey, updatedBytes, remainingTTL).Err()

		remaining := maxPasswordResetAttempts - otpData.Attempt
		return fmt.Errorf("invalid OTP, %d attempts remaining", remaining)
	}

	// ===== 6. OTP valid - Hash new password =====
	newPasswordHash, err := utils.HashPassword(req.NewPassword)
	if err != nil {
		return errors.New("failed to process new password")
	}

	// ===== 7. Update password in database =====
	if err := s.userRepo.UpdatePasswordHash(ctx, user.ID, newPasswordHash); err != nil {
		return fmt.Errorf("failed to update password: %w", err)
	}

	// ===== 8. Delete OTP from Redis =====
	_ = s.redisClient.Del(ctx, otpKey).Err()

	// // ===== 9. Invalidate all sessions (force re-login on all devices) =====
	// if err := s.revokeAllSessions(ctx, user.ID); err != nil {
	// 	log.Printf("[WARN] Failed to revoke sessions for user %s: %v", user.ID, err)
	// } optional

	// ===== 10. Invalidate user cache =====
	userCacheKey := constants.KeyUserCache(user.ID.String())
	_ = s.redisClient.Del(ctx, userCacheKey).Err()

	return nil
}

// ========== UNIFIED ROLE SELECTION (NEW FLOW) ==========

// GetMyRoles returns unified list of system roles and organization roles
func (s *AuthService) GetMyRoles(ctx context.Context, userID uuid.UUID) (*dto.GetMyRolesResponseDto, error) {
	roles, err := s.buildUnifiedRoles(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &dto.GetMyRolesResponseDto{Roles: roles}, nil
}

// buildUnifiedRoles fetches both SystemRoles and OrganizationRoles, returns as UnifiedRoleDto list
func (s *AuthService) buildUnifiedRoles(ctx context.Context, userID uuid.UUID) ([]dto.UnifiedRoleDto, error) {
	var roles []dto.UnifiedRoleDto

	// 1. Get system roles (e.g., "Giáo viên tự do", "Học sinh")
	systemRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, fmt.Errorf("failed to load system roles: %w", err)
	}
	for _, sr := range systemRoles {
		if sr.SystemRole == nil {
			continue
		}
		roles = append(roles, dto.UnifiedRoleDto{
			ID:          sr.SystemRoleID.String(), // SystemRole.ID — SelectRole luôn nhận SystemRole.ID
			Type:        "system",
			RoleName:    sr.SystemRole.Name,
			DisplayName: sr.SystemRole.Name, // e.g., "Giáo viên tự do"
		})
	}

	// 2. Get organization roles (e.g., "Kế toán - Trường PTIT")
	orgRoles, err := s.userOrgRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, fmt.Errorf("failed to load organization roles: %w", err)
	}
	for _, or := range orgRoles {
		if or.Role == nil || or.Organization == nil {
			continue
		}
		orgID := or.OrganizationID.String()
		orgName := or.Organization.Name
		roles = append(roles, dto.UnifiedRoleDto{
			ID:               or.RoleID.String(), // Role.ID (role definition) — không phải UserOrgRole.ID
			Type:             "organization",
			RoleName:         or.Role.Name,
			OrganizationID:   &orgID,
			OrganizationName: &orgName,
			DisplayName:      orgRoleDisplayName(or.Role.Name, or.Organization.Name),
		})
	}

	return roles, nil
}

// selfServiceSystemRoles là allowlist DUY NHẤT (SSOT) các system role được phép TỰ CẤP,
// dùng chung cho cả SelectRole (đăng nhập lần đầu) lẫn POST /auth/me/profiles (tạo thêm
// profile sau này) — đúng tên trong data/roles.json.
//
// B-01 (review vòng 1, đã điều chỉnh theo quyết định cuối của team-lead 260909): ban đầu
// chỉ mở STUDENT/PARENT, nhưng backend hiện KHÔNG có luồng duyệt hồ sơ giáo viên nào khác
// (data/roles.json không có role TEACHER_APPLICANT) — nếu chặn luôn TEACHER thì việc đăng
// ký làm giáo viên sẽ chết hẳn, không còn đường hợp lệ nào để lấy role TEACHER. Vì vậy mở
// thêm TEACHER vào allowlist tự-cấp. ORG_OWNER và SYSTEM_ADMIN KHÔNG có trong allowlist —
// hai role này chỉ được cấp qua route admin đã gate quyền
// (POST /api/users/:user_id/system-roles, yêu cầu ROLES_MANAGE_SYSTEM).
//
// Phase 3 (2026-09-28, quyết định #4 của chủ dự án): luồng duyệt hồ sơ giáo viên ĐÃ có. Người
// đăng ký làm giáo viên giờ TỰ nhận TEACHER_APPLICANT (chỉ xem trạng thái + sửa hồ sơ, KHÔNG có
// COURSES_CREATE); role TEACHER chỉ được cấp khi admin duyệt hồ sơ
// (POST /api/admin/teacher-applications/:userId/approve) — TEACHER bị gỡ khỏi allowlist tự-cấp.
var selfServiceSystemRoles = map[string]bool{
	"STUDENT":           true,
	"PARENT":            true,
	"TEACHER_APPLICANT": true,
}

// isSelfServiceSystemRole trả về true nếu roleName nằm trong allowlist tự-cấp. Đây là
// checkpoint DUY NHẤT quyết định "user có được tự gán role này cho chính mình không" —
// SelectRole, GetSystemRoleOptions và CreateProfile đều phải gọi hàm này, không được tự
// định nghĩa allowlist/blocklist riêng (tránh lặp lại lỗ hổng B-01: hai nơi lệch nhau).
func isSelfServiceSystemRole(roleName string) bool {
	return selfServiceSystemRoles[roleName]
}

// SelectRole selects a role during login flow (using session_token)
func (s *AuthService) SelectRole(ctx context.Context, req dto.SelectRoleRequestDto) (*dto.SelectRoleResponseDto, error) {
	// 1. Get pending login from Redis
	pendingKey := constants.KeyPendingLogin(req.SessionToken)
	pendingData, err := s.redisClient.Get(ctx, pendingKey).Result()
	if err == redis.Nil {
		return nil, errors.New("session expired or invalid, please login again")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get pending login: %w", err)
	}

	var pending PendingLogin
	if err := json.Unmarshal([]byte(pendingData), &pending); err != nil {
		return nil, fmt.Errorf("failed to parse pending login: %w", err)
	}

	userID, _ := uuid.Parse(pending.UserID)
	roleID, err := uuid.Parse(req.RoleID)
	if err != nil {
		return nil, errors.New("invalid role_id format")
	}

	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, errors.New("user not found")
	}

	// 2. Validate role và build active role
	//    role_id luôn là SystemRole.ID — backend tự tìm/tạo UserSystemRole
	var activeRole dto.UnifiedRoleDto
	if req.RoleType == "system" {
		// Validate system role tồn tại
		systemRole, err := s.systemRoleRepo.GetSystemRoleByID(ctx, roleID)
		if err != nil || systemRole == nil {
			return nil, errors.New("invalid system role")
		}

		// Tìm UserSystemRole đã có cho user + system role này
		existing, err := s.userSystemRoleRepo.FindByUserAndSystemRole(ctx, userID, roleID)
		if err != nil {
			return nil, fmt.Errorf("failed to check existing role: %w", err)
		}

		if existing != nil && existing.Status != model.UserSystemRoleStatusActive {
			// Vai đã bị thu hồi/vô hiệu: không cấp token mang vai này (các cổng so chuỗi claim như open-design,
			// lesson code, DenyActiveRole tin claim), cũng không tự kích hoạt lại thay quản trị viên.
			return nil, errors.New("user does not have this system role")
		}
		if existing != nil {
			// Đã có và đang ACTIVE → dùng lại
			activeRole = dto.UnifiedRoleDto{
				ID:          existing.ID.String(),
				Type:        "system",
				RoleName:    systemRole.Name,
				DisplayName: systemRole.Name,
			}
		} else if isSelfServiceSystemRole(systemRole.Name) {
			// C-01 (audit 260909): trước đây nhánh này tự cấp BẤT KỲ system role nào
			// (kể cả admin) cho user gọi API — vì GetAllSystemRoles là route public nên
			// attacker chỉ cần lấy UUID role admin rồi gọi SelectRole là leo quyền thành công.
			// Chỉ còn tự-cấp cho các role self-service của luồng đăng ký lần đầu
			// (STUDENT/PARENT theo data/roles.json); mọi role khác (kể cả TEACHER) phải được
			// SYSTEM_ADMIN gán qua POST /api/users/:user_id/system-roles (đã gate bằng
			// permission ROLES_MANAGE_SYSTEM).
			newUserRole := &model.UserSystemRole{
				UserID:       userID,
				SystemRoleID: roleID,
				GrantedAt:    time.Now(),
				Status:       model.UserSystemRoleStatusActive,
			}
			if err := s.userSystemRoleRepo.Create(ctx, newUserRole); err != nil {
				return nil, fmt.Errorf("failed to assign role: %w", err)
			}

			activeRole = dto.UnifiedRoleDto{
				ID:          newUserRole.ID.String(),
				Type:        "system",
				RoleName:    systemRole.Name,
				DisplayName: systemRole.Name,
			}
		} else {
			return nil, errors.New("user does not have this system role")
		}
	} else if req.RoleType == "organization" {
		// Validate: role_id = Role.ID, organization_id = Organization.ID
		if req.OrganizationID == "" {
			return nil, errors.New("organization_id is required for organization role")
		}
		orgID, err := uuid.Parse(req.OrganizationID)
		if err != nil {
			return nil, errors.New("invalid organization_id format")
		}

		// Tìm UserOrgRole bằng (user, role, org)
		existing, err := s.userOrgRoleRepo.FindByUserRoleAndOrg(ctx, userID, roleID, orgID)
		if err != nil {
			return nil, fmt.Errorf("failed to check organization role: %w", err)
		}
		if existing == nil || existing.Role == nil || existing.Organization == nil ||
			existing.Status != model.UserOrgRoleStatusActive || existing.Role.Status != model.RoleStatusActive {
			// Vai tổ chức đã bị gỡ (status khác active) hoặc role bị vô hiệu hoá thì không được thành claim active_role.
			return nil, errors.New("user does not have this organization role")
		}

		orgIDStr := existing.OrganizationID.String()
		orgName := existing.Organization.Name
		activeRole = dto.UnifiedRoleDto{
			ID:               existing.RoleID.String(), // Role.ID (role definition)
			Type:             "organization",
			RoleName:         existing.Role.Name,
			OrganizationID:   &orgIDStr,
			OrganizationName: &orgName,
			DisplayName:      orgRoleDisplayName(existing.Role.Name, existing.Organization.Name),
		}
	} else {
		return nil, errors.New("invalid role_type: must be 'system' or 'organization'")
	}

	// 3. Complete login - generate tokens
	result, err := s.completeLoginUnified(ctx, user, pending.DeviceInfo, activeRole)
	if err != nil {
		return nil, err
	}

	// 4. Delete pending login from Redis
	_ = s.redisClient.Del(ctx, pendingKey).Err()

	return result, nil
}

// SwitchRole switches role while already logged in
func (s *AuthService) SwitchRole(ctx context.Context, userID uuid.UUID, deviceID uuid.UUID, req dto.SwitchRoleRequestDto) (*dto.SelectRoleResponseDto, error) {
	roleID, err := uuid.Parse(req.RoleID)
	if err != nil {
		return nil, errors.New("invalid role_id format")
	}

	user, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil || user == nil {
		return nil, errors.New("user not found")
	}

	// 1. Validate role ownership and build active role
	//    role_id luôn là SystemRole.ID (type=system) hoặc UserOrgRole.ID (type=organization)
	var activeRole dto.UnifiedRoleDto
	if req.RoleType == "system" {
		// Validate system role tồn tại
		systemRole, err := s.systemRoleRepo.GetSystemRoleByID(ctx, roleID)
		if err != nil || systemRole == nil {
			return nil, errors.New("invalid system role")
		}

		// Check user đã có role này chưa
		existing, err := s.userSystemRoleRepo.FindByUserAndSystemRole(ctx, userID, roleID)
		if err != nil {
			return nil, fmt.Errorf("failed to check system role: %w", err)
		}
		if existing == nil || existing.Status != model.UserSystemRoleStatusActive {
			// Vai đã bị thu hồi vẫn còn dòng user_system_roles (status khác active): không được switch vào, nếu không
			// giáo viên bị thu hồi lấy lại các cổng chỉ so chuỗi claim (open-design, lesson code, DenyActiveRole...).
			return nil, errors.New("user does not have this system role")
		}

		activeRole = dto.UnifiedRoleDto{
			ID:          systemRole.ID.String(),
			Type:        "system",
			RoleName:    systemRole.Name,
			DisplayName: systemRole.Name,
		}
	} else if req.RoleType == "organization" {
		if req.OrganizationID == "" {
			return nil, errors.New("organization_id is required for organization role")
		}
		orgID, err := uuid.Parse(req.OrganizationID)
		if err != nil {
			return nil, errors.New("invalid organization_id format")
		}

		existing, err := s.userOrgRoleRepo.FindByUserRoleAndOrg(ctx, userID, roleID, orgID)
		if err != nil {
			return nil, fmt.Errorf("failed to check organization role: %w", err)
		}
		if existing == nil || existing.Role == nil || existing.Organization == nil ||
			existing.Status != model.UserOrgRoleStatusActive || existing.Role.Status != model.RoleStatusActive {
			// Vai tổ chức đã bị gỡ (status khác active) hoặc role bị vô hiệu hoá thì không được thành claim active_role.
			return nil, errors.New("user does not have this organization role")
		}

		orgIDStr := existing.OrganizationID.String()
		orgName := existing.Organization.Name
		activeRole = dto.UnifiedRoleDto{
			ID:               existing.RoleID.String(),
			Type:             "organization",
			RoleName:         existing.Role.Name,
			OrganizationID:   &orgIDStr,
			OrganizationName: &orgName,
			DisplayName:      orgRoleDisplayName(existing.Role.Name, existing.Organization.Name),
		}
	} else {
		return nil, errors.New("invalid role_type: must be 'system' or 'organization'")
	}

	// 2. Get device info from session
	deviceInfo := dto.DeviceInfoDTO{DeviceID: deviceID.String()}
	sessionKey := constants.KeySession(userID.String())
	sessionData, err := s.redisClient.HGet(ctx, sessionKey, deviceID.String()).Result()
	if err == nil {
		var sess struct {
			DeviceName string `json:"device_name"`
			UserAgent  string `json:"user_agent"`
		}
		if json.Unmarshal([]byte(sessionData), &sess) == nil {
			deviceInfo.DeviceName = sess.DeviceName
			deviceInfo.UserAgent = sess.UserAgent
		}
	}

	// 3. Complete login with new role
	return s.completeLoginUnified(ctx, user, deviceInfo, activeRole)
}

// ErrOrgRoleNameReserved: org role được chọn có tên trùng vai hệ thống. Handler trả 400 ORG_ROLE_NAME_RESERVED.
var ErrOrgRoleNameReserved = errors.New("organization role name collides with a system role name; ask the organization owner to rename it")

// hàm này tương tự completeLogin cũ nhưng dùng UnifiedRoleDto để hỗ trợ cả system role và org role, giúp code sạch hơn
func (s *AuthService) completeLoginUnified(
	ctx context.Context,
	user *model.User,
	deviceInfo dto.DeviceInfoDTO,
	activeRole dto.UnifiedRoleDto,
) (*dto.SelectRoleResponseDto, error) {
	deviceID, _ := uuid.Parse(deviceInfo.DeviceID)

	// Review #144 (phát hiện 1): org role tên trùng vai hệ thống (dữ liệu cũ hoặc ghi thẳng DB, vì API tạo vai nay đã chặn)
	// không được thành claim active_role, nếu không người được gán vai qua được các cổng chỉ so chuỗi claim. Từ chối
	// thay vì đổi định dạng claim: web đang đọc nguyên tên (ORG_OWNER...). Đặt ở đây vì SelectRole và SwitchRole đều đi
	// qua hàm này với role_type=organization.
	if activeRole.Type == "organization" && model.OrgRoleNameBlockedForToken(activeRole.RoleName) {
		return nil, ErrOrgRoleNameReserved
	}
	// Tên org role trùng một system role TUỲ CHỈNH (vd "COACH", không phân biệt hoa thường) cũng bị chặn: claim
	// active_role chỉ mang tên, PermissionChecker tra system role theo tên nên người giữ cả hai sẽ được quyền system
	// trong ngữ cảnh tổ chức. ORG_OWNER là org role chủ tổ chức do hệ thống tạo, được phép (xem OrgRoleNameBlockedForToken).
	if activeRole.Type == "organization" && strings.ToUpper(strings.TrimSpace(activeRole.RoleName)) != "ORG_OWNER" {
		taken, err := s.systemRoleRepo.SystemRoleNameTakenFold(ctx, strings.TrimSpace(activeRole.RoleName), uuid.Nil)
		if err != nil {
			return nil, fmt.Errorf("failed to check organization role name: %w", err)
		}
		if taken {
			return nil, ErrOrgRoleNameReserved
		}
	}

	// Get/increment user version
	userVersionKey := constants.KeyUserVersion(user.ID.String())
	userVersion := int64(1)
	userVerStr, err := s.redisClient.Get(ctx, userVersionKey).Result()
	if err == nil {
		userVersion, _ = strconv.ParseInt(userVerStr, 10, 64)
	} else if err == redis.Nil {
		_ = s.redisClient.Set(ctx, userVersionKey, userVersion, 0).Err()
	}

	var activeOrgID *uuid.UUID
	if activeRole.Type == "organization" && activeRole.OrganizationID != nil {
		parsed, _ := uuid.Parse(*activeRole.OrganizationID)
		activeOrgID = &parsed
	}

	// Generate tokens - use RoleName for JWT (for backward compatibility with middleware)
	accessToken, refreshToken, err := utils.GenerateTokens(s.cfg, user.ID, deviceID, activeRole.RoleName, activeOrgID, userVersion)
	if err != nil {
		return nil, err
	}

	// Save refresh token
	refreshKey := constants.KeyRefresh(user.ID.String())
	if err := s.redisClient.HSet(ctx, refreshKey, deviceID.String(), refreshToken).Err(); err != nil {
		return nil, err
	}
	s.redisClient.Expire(ctx, refreshKey, s.cfg.JWTRefreshExpiration)

	// Save session info
	type deviceSession struct {
		DeviceID   uuid.UUID `json:"device_id"`
		DeviceName string    `json:"device_name"`
		UserAgent  string    `json:"user_agent"`
		LoggedInAt string    `json:"logged_in_at"`
	}
	sess := deviceSession{
		DeviceID:   deviceID,
		DeviceName: deviceInfo.DeviceName,
		UserAgent:  deviceInfo.UserAgent,
		LoggedInAt: time.Now().Format(time.RFC3339),
	}
	sessBytes, _ := json.Marshal(sess)
	sessionKey := constants.KeySession(user.ID.String())
	_ = s.redisClient.HSet(ctx, sessionKey, deviceID.String(), sessBytes).Err()
	s.redisClient.Expire(ctx, sessionKey, s.cfg.JWTRefreshExpiration)

	// Build response
	return &dto.SelectRoleResponseDto{
		Completed:    true,
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		User:         userResponseFromModel(user),
		ActiveRole:   activeRole,
		CurrentDevice: &dto.DeviceSessionDto{
			DeviceID:   deviceID.String(),
			DeviceName: deviceInfo.DeviceName,
			UserAgent:  deviceInfo.UserAgent,
			LoggedInAt: sess.LoggedInAt,
			IsCurrent:  true,
		},
	}, nil
}

// ========== PROFILE MANAGEMENT ==========

// GetSystemRoleOptions returns available system roles for creating profiles.
// B-01: chỉ trả về role nằm trong allowlist tự-cấp (isSelfServiceSystemRole) — trước đây
// hàm này chỉ lọc theo protectedRoles={SYSTEM_ADMIN}, nên vẫn trả về ORG_OWNER, để lộ UUID
// của role đó cho client rồi tự gán qua POST /auth/me/profiles (xem CreateProfile bên dưới).
func (s *AuthService) GetSystemRoleOptions(ctx context.Context) ([]dto.SystemRoleOptionDto, error) {
	roles, _, err := s.systemRoleRepo.GetAllSystemRoles(ctx, 1, 100, "", "active")
	if err != nil {
		return nil, fmt.Errorf("failed to get system roles: %w", err)
	}

	result := make([]dto.SystemRoleOptionDto, 0, len(roles))
	for _, role := range roles {
		if !isSelfServiceSystemRole(role.Name) {
			continue
		}
		var desc *string
		if role.Description.Valid {
			desc = &role.Description.String
		}
		result = append(result, dto.SystemRoleOptionDto{
			ID:          role.ID.String(),
			Name:        role.Name,
			Description: desc,
		})
	}
	return result, nil
}

// GetMyProfiles returns all profiles (UserSystemRoles) of a user
func (s *AuthService) GetMyProfiles(ctx context.Context, userID uuid.UUID) ([]dto.ProfileDto, error) {
	userRoles, err := s.userSystemRoleRepo.FindByUserIDWithDetails(ctx, userID, "active")
	if err != nil {
		return nil, fmt.Errorf("failed to get user profiles: %w", err)
	}

	result := make([]dto.ProfileDto, 0, len(userRoles))
	for _, ur := range userRoles {
		if ur.SystemRole == nil {
			continue
		}
		var desc *string
		if ur.SystemRole.Description.Valid {
			desc = &ur.SystemRole.Description.String
		}
		result = append(result, dto.ProfileDto{
			ID:           ur.ID.String(),
			SystemRoleID: ur.SystemRoleID.String(),
			RoleName:     ur.SystemRole.Name,
			Description:  desc,
			Status:       ur.Status,
			CreatedAt:    ur.CreatedAt.Format(time.RFC3339),
		})
	}
	return result, nil
}

// CreateProfile creates a new profile for user with given system role
func (s *AuthService) CreateProfile(ctx context.Context, userID uuid.UUID, req dto.CreateProfileRequestDto) (*dto.ProfileDto, error) {
	systemRoleID, err := uuid.Parse(req.SystemRoleID)
	if err != nil {
		return nil, errors.New("invalid system_role_id")
	}

	// Check if system role exists
	systemRole, err := s.systemRoleRepo.GetSystemRoleByID(ctx, systemRoleID)
	if err != nil {
		return nil, fmt.Errorf("failed to get system role: %w", err)
	}
	if systemRole == nil {
		return nil, errors.New("system role not found")
	}

	// B-01 (BLOCKER, review vòng 1): trước đây chỉ chặn đúng "SYSTEM_ADMIN"
	// (protectedRoles), nên user thường tự gán được ORG_OWNER hoặc bất kỳ role nào khác
	// qua route này — vô hiệu hóa hoàn toàn allowlist đã siết ở SelectRole (C-01).
	// Giờ dùng chung isSelfServiceSystemRole (SSOT) với SelectRole: chỉ STUDENT/PARENT/
	// TEACHER được tự cấp; ORG_OWNER/SYSTEM_ADMIN chỉ admin gán được.
	if !isSelfServiceSystemRole(systemRole.Name) {
		return nil, errors.New("this role cannot be self-assigned")
	}

	// Check if user already has this profile
	existing, err := s.userSystemRoleRepo.FindByUserAndSystemRole(ctx, userID, systemRoleID)
	if err != nil {
		return nil, fmt.Errorf("failed to check existing profile: %w", err)
	}
	if existing != nil {
		return nil, errors.New("you already have this profile")
	}

	// Create new profile
	userSystemRole := &model.UserSystemRole{
		UserID:       userID,
		SystemRoleID: systemRoleID,
		Status:       "active",
		GrantedAt:    time.Now(),
	}
	if err := s.userSystemRoleRepo.Create(ctx, userSystemRole); err != nil {
		return nil, fmt.Errorf("failed to create profile: %w", err)
	}

	var desc *string
	if systemRole.Description.Valid {
		desc = &systemRole.Description.String
	}
	return &dto.ProfileDto{
		ID:           userSystemRole.ID.String(),
		SystemRoleID: systemRoleID.String(),
		RoleName:     systemRole.Name,
		Description:  desc,
		Status:       userSystemRole.Status,
		CreatedAt:    userSystemRole.CreatedAt.Format(time.RFC3339),
	}, nil
}

// DeleteProfile removes a profile from user
func (s *AuthService) DeleteProfile(ctx context.Context, userID uuid.UUID, profileID uuid.UUID) error {
	// Check if profile exists and belongs to user
	profile, err := s.userSystemRoleRepo.FindByID(ctx, profileID)
	if err != nil {
		return fmt.Errorf("failed to find profile: %w", err)
	}
	if profile == nil {
		return errors.New("profile not found")
	}
	if profile.UserID != userID {
		return errors.New("profile does not belong to you")
	}

	// Check if user has at least 2 profiles (can't delete last one)
	profiles, err := s.userSystemRoleRepo.FindByUserID(ctx, userID, "active")
	if err != nil {
		return fmt.Errorf("failed to count profiles: %w", err)
	}
	if len(profiles) <= 1 {
		return errors.New("cannot delete your last profile")
	}

	// Soft delete
	if err := s.userSystemRoleRepo.Delete(ctx, profileID); err != nil {
		return fmt.Errorf("failed to delete profile: %w", err)
	}

	// Security: Increment user_version to invalidate existing tokens
	// Forces user to re-login with updated profiles
	userVersionKey := constants.KeyUserVersion(userID.String())
	s.redisClient.Incr(ctx, userVersionKey)

	return nil
}

// Thêm hàm này để login vào ngày sau khi OAuth thành công, trước khi chọn role (nếu có nhiều role)
// Vẫn đủ các case:
// - 1 role: login thẳng, trả token + role info
// - >1 role: trả session_token tạm, FE gọi select-role để hoàn tất login
// - 0 role: lỗi, không cho login, tạo thêm role học sinh cho user rồi mới login được (tránh trường hợp user có tài khoản nhưng không có role nào, dẫn đến không thể login)
func (s *AuthService) LoginWithOAuth(ctx context.Context, user *model.User, deviceInfo dto.DeviceInfoDTO) (*dto.LoginResponseDto, error) {
	if !user.IsActive {
		return nil, errors.New("account is deactivated")
	}
	s.recordLastLogin(ctx, user.ID)

	unifiedRoles, err := s.buildUnifiedRoles(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to build unified roles: %w", err)
	}

	// case: 0 role → user mới qua OAuth chưa chọn role, trả về session_token + flag để FE redirect sang chọn role đăng ký
	if len(unifiedRoles) == 0 {
		sessionToken := uuid.New().String()
		pending := PendingLogin{
			UserID:     user.ID.String(),
			DeviceInfo: deviceInfo,
			CreatedAt:  time.Now().Format(time.RFC3339),
		}
		pendingBytes, err := json.Marshal(pending)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal pending login: %w", err)
		}
		pendingKey := constants.KeyPendingLogin(sessionToken)
		if err := s.redisClient.Set(ctx, pendingKey, pendingBytes, 10*time.Minute).Err(); err != nil {
			return nil, fmt.Errorf("failed to save pending login: %w", err)
		}
		return &dto.LoginResponseDto{
			Completed:             false,
			SessionToken:          sessionToken,
			NeedsRoleRegistration: true,
			User:                  userPtr(userResponseFromModel(user)),
		}, nil
	}

	if len(unifiedRoles) > 1 {
		sessionToken := uuid.New().String()
		pending := PendingLogin{
			UserID:     user.ID.String(),
			DeviceInfo: deviceInfo,
			CreatedAt:  time.Now().Format(time.RFC3339),
		}
		pendingBytes, err := json.Marshal(pending)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal pending login: %w", err)
		}
		pendingKey := constants.KeyPendingLogin(sessionToken)
		if err := s.redisClient.Set(ctx, pendingKey, pendingBytes, 5*time.Minute).Err(); err != nil {
			return nil, fmt.Errorf("failed to save pending login: %w", err)
		}
		return &dto.LoginResponseDto{
			Completed:    true,
			SessionToken: sessionToken,
			Roles:        unifiedRoles,
		}, nil
	}
	singleRole := unifiedRoles[0]
	result, err := s.completeLoginUnified(ctx, user, deviceInfo, singleRole)
	if err != nil {
		return nil, err
	}

	return &dto.LoginResponseDto{
		Completed:     true,
		Roles:         unifiedRoles,
		AccessToken:   result.AccessToken,
		RefreshToken:  result.RefreshToken,
		User:          &result.User,
		ActiveRole:    &singleRole,
		CurrentDevice: result.CurrentDevice,
	}, nil
}

// dateOfBirthChanges: ngày sinh gửi lên khác ngày đang lưu. Form sửa hồ sơ gửi lại cả ngày sinh cũ, nên
// gửi trùng không được tính là sửa (không bị chặn khi đang liên kết phụ huynh).
func (s *AuthService) dateOfBirthChanges(ctx context.Context, userID uuid.UUID, dob time.Time) (bool, error) {
	current, err := s.userRepo.FindUserByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("failed to get user: %w", err)
	}
	if current == nil || current.DateOfBirth == nil {
		return true, nil
	}
	return current.DateOfBirth.Format("2006-01-02") != dob.Format("2006-01-02"), nil
}
