package service

// Chuyển quyền sở hữu tổ chức (GD0 B0d). Chủ tổ chức (vai tên ORG_OWNER, không phải quyền: ORG_ADMIN có đủ 30 quyền tổ chức
// nhưng không chuyển được) tạo yêu cầu cho một thành viên đang hoạt động, đã xác minh email, xác nhận lại bằng mật khẩu của
// mình (tài khoản có mật khẩu); người nhận xác nhận bằng OTP gửi tới email của họ. Yêu cầu nằm ở Redis (mỗi tổ chức một yêu
// cầu, yêu cầu mới ghi đè), chỉ lưu hash của OTP. Mọi chủ tổ chức nhận email báo khi có yêu cầu và khi đã chuyển. Bước chuyển
// chạy trong một transaction giữ khoá dòng users + dòng chủ tổ chức (repository.TransferOrgOwnership).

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
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/config"
	"study.com/v1/internal/constants"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	orgOwnerTransferTTL         = 15 * time.Minute
	orgOwnerTransferMaxAttempts = 5
)

var (
	ErrOwnershipTransferOwnerOnly = apperr.ForbiddenCode("ORG_OWNER_ONLY",
		"Chỉ chủ tổ chức mới chuyển được quyền sở hữu tổ chức.")
	ErrOwnershipTransferOrgNotFound = &apperr.KnownError{Status: 404, Code: "ORG_NOT_FOUND",
		Message: "Không tìm thấy tổ chức."}
	ErrOwnershipTransferOrgInactive = apperr.ConflictCode("ORG_NOT_ACTIVE",
		"Tổ chức đang không hoạt động nên không chuyển được quyền sở hữu.")
	ErrOwnershipTransferFeeLocked = apperr.ForbiddenCode("PLATFORM_FEE_EXPIRED",
		"Phí sàn của tổ chức đã hết hạn nên tạm không chuyển được quyền sở hữu. Vui lòng thanh toán phí sàn trước.")
	ErrOwnershipTransferSelf = apperr.BadRequestCode("TRANSFER_TARGET_SELF",
		"Không thể chuyển quyền sở hữu cho chính mình.")
	ErrOwnershipTransferTargetNotMember = apperr.BadRequestCode("TRANSFER_TARGET_NOT_MEMBER",
		"Người nhận phải là thành viên đang hoạt động của tổ chức.")
	ErrOwnershipTransferTargetUnverified = apperr.BadRequestCode("TRANSFER_TARGET_UNVERIFIED",
		"Người nhận chưa xác minh email nên chưa nhận được quyền sở hữu.")
	ErrOwnershipTransferTargetAlreadyOwner = apperr.ConflictCode("TRANSFER_TARGET_ALREADY_OWNER",
		"Người nhận đã là chủ tổ chức.")
	ErrOwnershipTransferNotFound = &apperr.KnownError{Status: 404, Code: "TRANSFER_NOT_FOUND",
		Message: "Không có yêu cầu chuyển quyền sở hữu nào đang chờ bạn, hoặc yêu cầu đã hết hạn."}
	ErrOwnershipTransferStale = apperr.ConflictCode("TRANSFER_STALE",
		"Yêu cầu chuyển quyền sở hữu không còn hợp lệ (người chuyển không còn là chủ, hoặc người nhận không còn trong tổ chức). Hãy tạo yêu cầu mới.")
	ErrOwnershipTransferInvalidKeepAs = apperr.BadRequestCode("ERR_VALIDATION",
		"keep_as phải là ORG_ADMIN hoặc none.")
	// ErrOwnershipTransferRoleMissing (review L5): tổ chức thiếu vai mặc định cần cho bước chuyển (ORG_OWNER, hoặc ORG_ADMIN
	// khi keep_as = ORG_ADMIN). Chặn ngay khi tạo yêu cầu thay vì để người nhận nhập mã rồi mới lỗi.
	ErrOwnershipTransferRoleMissing = apperr.ConflictCode("ORG_DEFAULT_ROLE_MISSING",
		"Tổ chức đang thiếu vai mặc định cần cho việc chuyển quyền sở hữu. Vui lòng liên hệ quản trị hệ thống.")
	// Review M2: xác nhận lại bằng mật khẩu của người chuyển (cùng mã với xoá tài khoản).
	ErrOwnershipTransferPasswordRequired = apperr.BadRequestCode("ERR_PASSWORD_REQUIRED",
		"Vui lòng nhập mật khẩu của bạn để xác nhận chuyển quyền sở hữu.")
	ErrOwnershipTransferInvalidPassword = apperr.BadRequestCode("ERR_INVALID_PASSWORD", "Mật khẩu không đúng.")
	// ErrOwnershipTransferInitiatorOTPSent (review verify): tài khoản người chuyển chưa có mật khẩu và chưa gửi
	// initiator_otp -> đã gửi mã tới email người chuyển; không phải lỗi (202), web hiện ô nhập mã rồi gửi lại cùng body.
	ErrOwnershipTransferInitiatorOTPSent = &apperr.KnownError{Status: 202, Code: "INITIATOR_OTP_SENT",
		Message: "Đã gửi mã xác nhận tới email của bạn. Nhập mã để gửi yêu cầu chuyển quyền sở hữu."}
)

// OrgFeeLockChecker: phần của PlatformFeeLock mà chuyển quyền cần (tổ chức đang hết hạn phí sàn).
type OrgFeeLockChecker interface {
	OwnerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time)
}

// OrgOwnershipStore: phần của UserOrganizationRoleRepository mà chuyển quyền cần.
type OrgOwnershipStore interface {
	IsActiveOrgOwner(ctx context.Context, orgID, userID uuid.UUID) (bool, error)
	ActiveOrgOwnerIDs(ctx context.Context, orgID uuid.UUID) ([]uuid.UUID, error)
	OrgDefaultRoleExists(ctx context.Context, orgID uuid.UUID, name string) (bool, error)
	OwnershipTransferTargetStatus(ctx context.Context, orgID, userID uuid.UUID) (repository.OwnershipTransferTarget, error)
	TransferOrgOwnership(ctx context.Context, orgID, fromUserID, toUserID uuid.UUID, keepAsAdmin bool) error
}

type orgReader interface {
	GetOrganizationByID(ctx context.Context, id uuid.UUID) (*model.Organization, error)
}

type userReader interface {
	FindUserByID(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// orgOwnerTransfer: yêu cầu đang chờ lưu ở Redis.
type orgOwnerTransfer struct {
	From      uuid.UUID `json:"from"`
	To        uuid.UUID `json:"to"`
	KeepAs    string    `json:"keep_as"`
	OTPHash   string    `json:"otp_hash"`
	Email     string    `json:"email"`
	ExpiresAt time.Time `json:"expires_at"`
}

// OwnershipTransferNotice: email báo cho một chủ tổ chức (không có OTP). Accepted=false: có yêu cầu; true: đã chuyển.
type OwnershipTransferNotice struct {
	To, OrgName, FromName, ToName string
	Accepted                      bool
}

type OrgOwnershipTransferService struct {
	store       OrgOwnershipStore
	orgs        orgReader
	users       userReader
	redis       *redis.Client
	feeLock     OrgFeeLockChecker
	roleChanged RoleChangeNotifier
	// sendOTP gửi mã tới người nhận, sendNotice báo cho các chủ tổ chức (đều chạy trong SafeGo). Test thay để bắt.
	sendOTP    func(orgID uuid.UUID, to, orgName, fromName, otp string) error
	sendNotice func(n OwnershipTransferNotice) error
	// sendInitiatorOTP gửi mã xác nhận cho người chuyển chưa có mật khẩu (SafeGo).
	sendInitiatorOTP func(to, orgName, toName, otp string) error
	now              func() time.Time
}

// initiatorOTP: OTP xác nhận người chuyển (tài khoản chưa có mật khẩu), gắn với đúng người nhận + keep_as đã yêu cầu.
type initiatorOTP struct {
	OTPHash string    `json:"otp_hash"`
	Email   string    `json:"email"`
	Target  uuid.UUID `json:"target"`
	KeepAs  string    `json:"keep_as"`
}

func NewOrgOwnershipTransferService(store OrgOwnershipStore, orgs orgReader, users userReader, rdb *redis.Client,
	feeLock OrgFeeLockChecker, roleChanged RoleChangeNotifier, cfg *config.Config) *OrgOwnershipTransferService {
	return &OrgOwnershipTransferService{
		store: store, orgs: orgs, users: users, redis: rdb, feeLock: feeLock, roleChanged: roleChanged,
		sendOTP: func(orgID uuid.UUID, to, orgName, fromName, otp string) error {
			frontendURL := ""
			if cfg != nil {
				frontendURL = cfg.FrontendURL
			}
			acceptURL := utils.OrgOwnerTransferAcceptURL(frontendURL, orgID)
			return utils.SendOrgOwnerTransferOTP(cfg, to, orgName, fromName, otp, acceptURL, int(orgOwnerTransferTTL/time.Minute))
		},
		sendNotice: func(n OwnershipTransferNotice) error {
			return utils.SendOrgOwnerTransferNotice(cfg, n.To, n.OrgName, n.FromName, n.ToName, n.Accepted)
		},
		sendInitiatorOTP: func(to, orgName, toName, otp string) error {
			return utils.SendOrgOwnerTransferInitiatorOTP(cfg, to, orgName, toName, otp, int(orgOwnerTransferTTL/time.Minute))
		},
		now: time.Now,
	}
}

// SetOTPSender thay hàm gửi mã (test).
func (s *OrgOwnershipTransferService) SetOTPSender(f func(orgID uuid.UUID, to, orgName, fromName, otp string) error) {
	s.sendOTP = f
}

// SetInitiatorOTPSender thay hàm gửi mã cho người chuyển chưa có mật khẩu (test).
func (s *OrgOwnershipTransferService) SetInitiatorOTPSender(f func(to, orgName, toName, otp string) error) {
	s.sendInitiatorOTP = f
}

// SetNoticeSender thay hàm gửi email báo cho chủ tổ chức (test).
func (s *OrgOwnershipTransferService) SetNoticeSender(f func(n OwnershipTransferNotice) error) {
	s.sendNotice = f
}

// Lua (review L1/L2/L3): mọi thao tác xoá/đếm trên yêu cầu là nguyên tử và chỉ tác động khi yêu cầu vẫn là bản đã đọc, để
// một yêu cầu mới ghi đè giữa chừng không bị xoá nhầm (kể cả bộ đếm lần sai của nó).
var (
	// KEYS[1]=yêu cầu, KEYS[2]=bộ đếm; ARGV[1]=giá trị đã đọc. Xoá cả hai khi yêu cầu còn đúng giá trị đó; trả 1/0.
	transferDeleteIfSame = redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then
redis.call('DEL', KEYS[1]) redis.call('DEL', KEYS[2]) return 1 end return 0`)
	// KEYS[1]=bộ đếm; ARGV[1]=TTL (ms). INCR + đặt hạn trong một bước (không còn bộ đếm thiếu TTL nếu tiến trình dừng giữa).
	transferIncrAttempts = redis.NewScript(`local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) < 0 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end return n`)
)

func transferKeys(orgID uuid.UUID) []string {
	return []string{constants.KeyOrgOwnerTransfer(orgID.String()), constants.KeyOrgOwnerTransferFails(orgID.String())}
}

// deleteIfSame: xoá yêu cầu (và bộ đếm) nếu nó vẫn là raw. Trả true khi đã xoá.
func (s *OrgOwnershipTransferService) deleteIfSame(ctx context.Context, orgID uuid.UUID, raw string) (bool, error) {
	n, err := transferDeleteIfSame.Run(ctx, s.redis, transferKeys(orgID), raw).Int64()
	if err != nil {
		return false, ErrDeleteOTPUnavailable
	}
	return n == 1, nil
}

// liveActiveOrg: tổ chức chưa xoá và đang hoạt động.
func (s *OrgOwnershipTransferService) liveActiveOrg(ctx context.Context, orgID uuid.UUID) (*model.Organization, error) {
	org, err := s.orgs.GetOrganizationByID(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if org == nil {
		return nil, ErrOwnershipTransferOrgNotFound
	}
	if org.Status != model.OrganizationStatusActive {
		return nil, ErrOwnershipTransferOrgInactive
	}
	return org, nil
}

func (s *OrgOwnershipTransferService) ensureNotFeeLocked(ctx context.Context, orgID uuid.UUID) error {
	if s.feeLock == nil {
		return nil
	}
	if locked, _ := s.feeLock.OwnerLocked(ctx, model.PlatformFeeTargetOrg, orgID); locked {
		return ErrOwnershipTransferFeeLocked
	}
	return nil
}

func (s *OrgOwnershipTransferService) requireOwner(ctx context.Context, orgID, userID uuid.UUID) error {
	ok, err := s.store.IsActiveOrgOwner(ctx, orgID, userID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOwnershipTransferOwnerOnly
	}
	return nil
}

// verifyInitiatorPassword (review M2): phiên của chủ tổ chức bị lấy cắp không đủ để chuyển quyền. Chỉ gọi cho tài khoản có
// mật khẩu; tài khoản chưa có mật khẩu xác nhận bằng OTP gửi tới email (verifyInitiatorOTP).
func verifyInitiatorPassword(u *model.User, password string) error {
	if password == "" {
		return ErrOwnershipTransferPasswordRequired
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return ErrOwnershipTransferInvalidPassword
	}
	return nil
}

func initiatorOTPKeys(orgID, userID uuid.UUID) []string {
	return []string{constants.KeyOrgOwnerTransferInitiatorOTP(orgID.String(), userID.String()),
		constants.KeyOrgOwnerTransferInitiatorOTPFails(orgID.String(), userID.String())}
}

// verifyInitiatorOTP (review verify, như verifyAccountDeleteOTP của xoá tài khoản): mỗi lần thử (đúng hay sai) giữ một lượt
// (INCR + hạn nguyên tử) TRƯỚC khi so mã, tối đa 5 lượt mỗi mã; lượt cuối sai thì huỷ mã. Mã gắn với người nhận + keep_as
// đã yêu cầu: đổi người nhận/keep_as thì mã cũ không dùng được (hết hạn, lấy mã mới). Trả giá trị đã đọc để dùng mã một lần
// (claimInitiatorOTP) sau khi qua mọi điều kiện. Không log mã.
func (s *OrgOwnershipTransferService) verifyInitiatorOTP(ctx context.Context, orgID uuid.UUID, u *model.User, targetID uuid.UUID, keepAs, otp string) (string, error) {
	if s.redis == nil {
		return "", ErrDeleteOTPUnavailable
	}
	keys := initiatorOTPKeys(orgID, u.ID)
	raw, err := s.redis.Get(ctx, keys[0]).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrDeleteOTPExpired
	}
	if err != nil {
		return "", ErrDeleteOTPUnavailable
	}
	var data initiatorOTP
	if json.Unmarshal([]byte(raw), &data) != nil || data.Email != utils.NormalizeEmail(u.Email) || data.Target != targetID || data.KeepAs != keepAs {
		if _, err := s.deleteInitiatorOTPIfSame(ctx, orgID, u.ID, raw); err != nil {
			return "", err
		}
		return "", ErrDeleteOTPExpired
	}
	tries, err := transferIncrAttempts.Run(ctx, s.redis, []string{keys[1]}, orgOwnerTransferTTL.Milliseconds()).Int64()
	if err != nil {
		return "", ErrDeleteOTPUnavailable
	}
	if tries > orgOwnerTransferMaxAttempts {
		if _, err := s.deleteInitiatorOTPIfSame(ctx, orgID, u.ID, raw); err != nil {
			return "", err
		}
		return "", ErrDeleteOTPTooManyTries
	}
	if !utils.VerifyOTP(otp, data.OTPHash, data.Email) {
		if tries >= orgOwnerTransferMaxAttempts {
			if _, err := s.deleteInitiatorOTPIfSame(ctx, orgID, u.ID, raw); err != nil {
				return "", err
			}
			return "", ErrDeleteOTPTooManyTries
		}
		return "", ErrDeleteOTPInvalid
	}
	return raw, nil
}

func (s *OrgOwnershipTransferService) deleteInitiatorOTPIfSame(ctx context.Context, orgID, userID uuid.UUID, raw string) (bool, error) {
	n, err := transferDeleteIfSame.Run(ctx, s.redis, initiatorOTPKeys(orgID, userID), raw).Int64()
	if err != nil {
		return false, ErrDeleteOTPUnavailable
	}
	return n == 1, nil
}

// sendInitiatorOTPCode tạo mã mới (ghi đè mã cũ, xoá bộ đếm) và gửi tới email người chuyển.
func (s *OrgOwnershipTransferService) sendInitiatorOTPCode(ctx context.Context, orgID uuid.UUID, u *model.User, targetID uuid.UUID, keepAs, orgName, toName string) error {
	if s.redis == nil {
		return ErrDeleteOTPUnavailable
	}
	otp, err := utils.GenerateOTP(6)
	if err != nil {
		return fmt.Errorf("generate otp: %w", err)
	}
	email := utils.NormalizeEmail(u.Email)
	raw, err := json.Marshal(initiatorOTP{OTPHash: utils.HashOTP(otp, email), Email: email, Target: targetID, KeepAs: keepAs})
	if err != nil {
		return err
	}
	keys := initiatorOTPKeys(orgID, u.ID)
	pipe := s.redis.TxPipeline()
	pipe.Set(ctx, keys[0], raw, orgOwnerTransferTTL)
	pipe.Del(ctx, keys[1])
	if _, err := pipe.Exec(ctx); err != nil {
		return ErrDeleteOTPUnavailable
	}
	utils.SafeGo(func() {
		if s.sendInitiatorOTP == nil {
			return
		}
		if err := s.sendInitiatorOTP(email, orgName, toName, otp); err != nil {
			log.Printf("[WARN] Failed to send ownership transfer initiator OTP for organization %s: %v", orgID, err)
		}
	})
	return nil
}

// Request: chủ tổ chức tạo (hoặc ghi đè) yêu cầu chuyển quyền cho targetID; OTP gửi tới email người nhận, email báo gửi tới
// mọi chủ tổ chức đang hiệu lực. Thứ tự kiểm (review L4): chủ tổ chức trước (người khác luôn nhận 403, không dò được tình
// trạng tổ chức), rồi mật khẩu, rồi tổ chức/phí sàn/người nhận/vai mặc định.
//
// Bước xác nhận người chuyển: tài khoản có mật khẩu nhập password; tài khoản chưa có mật khẩu (Google/Facebook) gửi lần đầu
// không có initiatorOTP -> qua hết các kiểm tra rồi gửi mã tới email người chuyển và trả ErrOwnershipTransferInitiatorOTPSent
// (202); gửi lại cùng body kèm initiatorOTP để tạo yêu cầu.
func (s *OrgOwnershipTransferService) Request(ctx context.Context, orgID, initiatorID, targetID uuid.UUID, keepAs, password, initiatorOTPCode string) (*dto.OrgOwnershipTransferDTO, error) {
	if keepAs != dto.OwnershipKeepAsAdmin && keepAs != dto.OwnershipKeepAsNone {
		return nil, ErrOwnershipTransferInvalidKeepAs
	}
	if err := s.requireOwner(ctx, orgID, initiatorID); err != nil {
		return nil, err
	}
	from, err := s.users.FindUserByID(ctx, initiatorID)
	if err != nil {
		return nil, err
	}
	if from == nil {
		return nil, ErrOwnershipTransferOwnerOnly
	}
	needInitiatorOTP, initiatorOTPRaw := false, ""
	switch {
	case userHasPassword(from.PasswordHash):
		if err := verifyInitiatorPassword(from, password); err != nil {
			return nil, err
		}
	case initiatorOTPCode == "":
		needInitiatorOTP = true
	default:
		raw, err := s.verifyInitiatorOTP(ctx, orgID, from, targetID, keepAs, initiatorOTPCode)
		if err != nil {
			return nil, err
		}
		initiatorOTPRaw = raw
	}
	org, err := s.liveActiveOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureNotFeeLocked(ctx, orgID); err != nil {
		return nil, err
	}
	if targetID == initiatorID {
		return nil, ErrOwnershipTransferSelf
	}
	st, err := s.store.OwnershipTransferTargetStatus(ctx, orgID, targetID)
	if err != nil {
		return nil, err
	}
	switch {
	case !st.Active || !st.Member:
		return nil, ErrOwnershipTransferTargetNotMember
	case st.Owner:
		return nil, ErrOwnershipTransferTargetAlreadyOwner
	case !st.Verified:
		return nil, ErrOwnershipTransferTargetUnverified
	}
	roles := []string{repository.OrgOwnerRoleName}
	if keepAs == dto.OwnershipKeepAsAdmin {
		roles = append(roles, repository.OrgAdminRoleName)
	}
	for _, name := range roles {
		ok, err := s.store.OrgDefaultRoleExists(ctx, orgID, name)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrOwnershipTransferRoleMissing
		}
	}
	to, err := s.users.FindUserByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if to == nil {
		return nil, ErrOwnershipTransferTargetNotMember
	}
	if s.redis == nil {
		return nil, ErrDeleteOTPUnavailable
	}
	if needInitiatorOTP {
		if err := s.sendInitiatorOTPCode(ctx, orgID, from, targetID, keepAs, org.Name, displayName(to)); err != nil {
			return nil, err
		}
		return nil, ErrOwnershipTransferInitiatorOTPSent
	}
	if initiatorOTPRaw != "" {
		// Dùng mã một lần: request song song cùng mã chỉ một request qua.
		ok, err := s.deleteInitiatorOTPIfSame(ctx, orgID, initiatorID, initiatorOTPRaw)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrDeleteOTPExpired
		}
	}
	otp, err := utils.GenerateOTP(6)
	if err != nil {
		return nil, fmt.Errorf("generate otp: %w", err)
	}
	email := utils.NormalizeEmail(to.Email)
	pending := orgOwnerTransfer{From: initiatorID, To: targetID, KeepAs: keepAs, OTPHash: utils.HashOTP(otp, email),
		Email: email, ExpiresAt: s.now().Add(orgOwnerTransferTTL).UTC()}
	raw, err := json.Marshal(pending)
	if err != nil {
		return nil, err
	}
	keys := transferKeys(orgID)
	pipe := s.redis.TxPipeline()
	pipe.Set(ctx, keys[0], raw, orgOwnerTransferTTL)
	pipe.Del(ctx, keys[1])
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, ErrDeleteOTPUnavailable
	}
	orgName, fromName, toName := org.Name, displayName(from), displayName(to)
	utils.SafeGo(func() {
		if err := s.sendOTP(orgID, email, orgName, fromName, otp); err != nil {
			log.Printf("[WARN] Failed to send ownership transfer OTP for organization %s: %v", orgID, err)
		}
	})
	s.notifyOwners(ctx, orgID, []uuid.UUID{initiatorID}, targetID, OwnershipTransferNotice{OrgName: orgName, FromName: fromName, ToName: toName})
	return transferDTO(orgID, pending, from, to), nil
}

// notifyOwners (review M2): email báo cho extra + mọi chủ tổ chức đang hiệu lực, trừ người nhận. Lỗi chỉ ghi log.
func (s *OrgOwnershipTransferService) notifyOwners(ctx context.Context, orgID uuid.UUID, extra []uuid.UUID, exclude uuid.UUID, n OwnershipTransferNotice) {
	ids, err := s.store.ActiveOrgOwnerIDs(ctx, orgID)
	if err != nil {
		log.Printf("[WARN] ownership transfer %s: cannot list owners for notice: %v", orgID, err)
	}
	seen := map[uuid.UUID]bool{exclude: true}
	var emails []string
	for _, id := range append(append([]uuid.UUID{}, extra...), ids...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		u, err := s.users.FindUserByID(ctx, id)
		if err != nil || u == nil || !u.IsActive || u.Email == "" {
			continue
		}
		emails = append(emails, utils.NormalizeEmail(u.Email))
	}
	if len(emails) == 0 || s.sendNotice == nil {
		return
	}
	utils.SafeGo(func() {
		for _, to := range emails {
			msg := n
			msg.To = to
			if err := s.sendNotice(msg); err != nil {
				log.Printf("[WARN] Failed to send ownership transfer notice for organization %s: %v", orgID, err)
			}
		}
	})
}

// Get: yêu cầu đang chờ của tổ chức. Chỉ chủ tổ chức hoặc chính người nhận thấy; người khác (và khi không có yêu cầu)
// nhận TRANSFER_NOT_FOUND.
func (s *OrgOwnershipTransferService) Get(ctx context.Context, orgID, callerID uuid.UUID) (*dto.OrgOwnershipTransferDTO, error) {
	pending, _, err := s.load(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if pending.To != callerID {
		owner, err := s.store.IsActiveOrgOwner(ctx, orgID, callerID)
		if err != nil {
			return nil, err
		}
		if !owner {
			return nil, ErrOwnershipTransferNotFound
		}
	}
	from, err := s.users.FindUserByID(ctx, pending.From)
	if err != nil {
		return nil, err
	}
	to, err := s.users.FindUserByID(ctx, pending.To)
	if err != nil {
		return nil, err
	}
	return transferDTO(orgID, *pending, from, to), nil
}

// Cancel: chủ tổ chức (bất kỳ chủ đang hiệu lực nào) huỷ yêu cầu đang chờ, hoặc người nhận từ chối (review L8,
// declined = true). Người khác: 403 ORG_OWNER_ONLY. Trả về yêu cầu vừa huỷ để ghi nhật ký.
func (s *OrgOwnershipTransferService) Cancel(ctx context.Context, orgID, callerID uuid.UUID) (*dto.OrgOwnershipTransferDTO, bool, error) {
	if s.redis == nil {
		return nil, false, ErrDeleteOTPUnavailable
	}
	pending, raw, err := s.load(ctx, orgID)
	if err != nil && !errors.Is(err, ErrOwnershipTransferNotFound) {
		return nil, false, err
	}
	declined := pending != nil && pending.To == callerID
	if !declined {
		if err := s.requireOwner(ctx, orgID, callerID); err != nil {
			return nil, false, err
		}
	}
	if pending == nil {
		return nil, false, ErrOwnershipTransferNotFound
	}
	ok, err := s.deleteIfSame(ctx, orgID, raw)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, ErrOwnershipTransferNotFound
	}
	return transferDTO(orgID, *pending, nil, nil), declined, nil
}

// Accept: người nhận nhập OTP. Mỗi lần thử giữ một lượt (INCR nguyên tử kèm hạn) TRƯỚC khi so mã (tối đa 5 lượt mỗi yêu
// cầu), so mã bằng hash constant-time, dùng mã một lần (compare-and-delete), rồi chuyển trong transaction có khoá. Phiên
// của cả hai người bị làm mới (user_version + marker đổi vai trò) để quyền mới có hiệu lực ngay; các chủ cũ nhận email báo.
func (s *OrgOwnershipTransferService) Accept(ctx context.Context, orgID, callerID uuid.UUID, otp string) (*dto.OrgOwnershipTransferDTO, error) {
	if s.redis == nil {
		return nil, ErrDeleteOTPUnavailable
	}
	keys := transferKeys(orgID)
	raw, err := s.redis.Get(ctx, keys[0]).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrOwnershipTransferNotFound
	}
	if err != nil {
		return nil, ErrDeleteOTPUnavailable
	}
	var pending orgOwnerTransfer
	if json.Unmarshal([]byte(raw), &pending) != nil {
		_, _ = s.deleteIfSame(ctx, orgID, raw)
		return nil, ErrOwnershipTransferNotFound
	}
	// Người khác không được biết có yêu cầu, và không tiêu lượt thử của người nhận.
	if pending.To != callerID {
		return nil, ErrOwnershipTransferNotFound
	}
	org, err := s.liveActiveOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if err := s.ensureNotFeeLocked(ctx, orgID); err != nil {
		return nil, err
	}
	to, err := s.users.FindUserByID(ctx, callerID)
	if err != nil {
		return nil, err
	}
	if to == nil || utils.NormalizeEmail(to.Email) != pending.Email {
		// Email người nhận đã đổi sau khi gửi mã: mã gửi tới email cũ không còn giá trị.
		_, _ = s.deleteIfSame(ctx, orgID, raw)
		return nil, ErrOwnershipTransferNotFound
	}

	tries, err := transferIncrAttempts.Run(ctx, s.redis, keys[1:], orgOwnerTransferTTL.Milliseconds()).Int64()
	if err != nil {
		return nil, ErrDeleteOTPUnavailable
	}
	if tries > orgOwnerTransferMaxAttempts {
		_, _ = s.deleteIfSame(ctx, orgID, raw)
		return nil, ErrDeleteOTPTooManyTries
	}
	if !utils.VerifyOTP(otp, pending.OTPHash, pending.Email) {
		if tries >= orgOwnerTransferMaxAttempts {
			_, _ = s.deleteIfSame(ctx, orgID, raw)
			return nil, ErrDeleteOTPTooManyTries
		}
		return nil, ErrDeleteOTPInvalid
	}
	claimed, err := s.deleteIfSame(ctx, orgID, raw)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, ErrOwnershipTransferNotFound
	}

	err = s.store.TransferOrgOwnership(ctx, orgID, pending.From, pending.To, pending.KeepAs == dto.OwnershipKeepAsAdmin)
	switch {
	case errors.Is(err, repository.ErrOwnershipTransferStale):
		return nil, ErrOwnershipTransferStale
	case errors.Is(err, repository.ErrLastOrgOwner):
		return nil, ErrLastOrgOwner
	case err != nil:
		return nil, err
	}
	for _, uid := range []uuid.UUID{pending.From, pending.To} {
		if s.roleChanged == nil {
			break
		}
		if err := s.roleChanged.MarkRoleChanged(ctx, uid); err != nil {
			log.Printf("[WARN] ownership transfer %s: failed to refresh sessions of user %s: %v", orgID, uid, err)
		}
	}
	from, err := s.users.FindUserByID(ctx, pending.From)
	if err != nil {
		from = nil
	}
	fromName := ""
	if from != nil {
		fromName = displayName(from)
	}
	s.notifyOwners(ctx, orgID, []uuid.UUID{pending.From}, pending.To,
		OwnershipTransferNotice{OrgName: org.Name, FromName: fromName, ToName: displayName(to), Accepted: true})
	return transferDTO(orgID, pending, from, to), nil
}

// load đọc yêu cầu đang chờ và giá trị thô (để xoá kiểu compare-and-delete).
func (s *OrgOwnershipTransferService) load(ctx context.Context, orgID uuid.UUID) (*orgOwnerTransfer, string, error) {
	if s.redis == nil {
		return nil, "", ErrOwnershipTransferNotFound
	}
	raw, err := s.redis.Get(ctx, constants.KeyOrgOwnerTransfer(orgID.String())).Result()
	if errors.Is(err, redis.Nil) {
		return nil, "", ErrOwnershipTransferNotFound
	}
	if err != nil {
		return nil, "", ErrDeleteOTPUnavailable
	}
	var pending orgOwnerTransfer
	if err := json.Unmarshal([]byte(raw), &pending); err != nil {
		return nil, "", ErrOwnershipTransferNotFound
	}
	return &pending, raw, nil
}

func transferUserDTO(id uuid.UUID, u *model.User) dto.OrgOwnershipTransferUserDTO {
	out := dto.OrgOwnershipTransferUserDTO{ID: id.String()}
	if u != nil {
		out.UserName = u.UserName
		out.FullName = u.FullName
	}
	return out
}

func transferDTO(orgID uuid.UUID, p orgOwnerTransfer, from, to *model.User) *dto.OrgOwnershipTransferDTO {
	return &dto.OrgOwnershipTransferDTO{
		OrganizationID: orgID.String(),
		From:           transferUserDTO(p.From, from),
		To:             transferUserDTO(p.To, to),
		KeepAs:         p.KeepAs,
		ExpiresAt:      utils.FormatTimestamp(p.ExpiresAt),
	}
}
