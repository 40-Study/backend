package service

// Chuyển quyền sở hữu tổ chức (GD0 B0d). Chủ tổ chức (vai tên ORG_OWNER, không phải quyền: ORG_ADMIN có đủ 30 quyền tổ chức
// nhưng không chuyển được) tạo yêu cầu cho một thành viên đang hoạt động, đã xác minh email; người nhận xác nhận bằng OTP
// gửi tới email của họ. Yêu cầu nằm ở Redis (mỗi tổ chức một yêu cầu, yêu cầu mới ghi đè), chỉ lưu hash của OTP. Bước
// chuyển chạy trong một transaction giữ khoá dòng chủ tổ chức (repository.TransferOrgOwnership).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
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
)

// OrgFeeLockChecker: phần của PlatformFeeLock mà chuyển quyền cần (tổ chức đang hết hạn phí sàn).
type OrgFeeLockChecker interface {
	OwnerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time)
}

// OrgOwnershipStore: phần của UserOrganizationRoleRepository mà chuyển quyền cần.
type OrgOwnershipStore interface {
	IsActiveOrgOwner(ctx context.Context, orgID, userID uuid.UUID) (bool, error)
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

type OrgOwnershipTransferService struct {
	store       OrgOwnershipStore
	orgs        orgReader
	users       userReader
	redis       *redis.Client
	feeLock     OrgFeeLockChecker
	roleChanged RoleChangeNotifier
	// sendOTP gửi mã tới người nhận (chạy trong SafeGo). Test thay để bắt mã.
	sendOTP func(to, orgName, fromName, otp string) error
	now     func() time.Time
}

func NewOrgOwnershipTransferService(store OrgOwnershipStore, orgs orgReader, users userReader, rdb *redis.Client,
	feeLock OrgFeeLockChecker, roleChanged RoleChangeNotifier, cfg *config.Config) *OrgOwnershipTransferService {
	return &OrgOwnershipTransferService{
		store: store, orgs: orgs, users: users, redis: rdb, feeLock: feeLock, roleChanged: roleChanged,
		sendOTP: func(to, orgName, fromName, otp string) error {
			return utils.SendOrgOwnerTransferOTP(cfg, to, orgName, fromName, otp, int(orgOwnerTransferTTL/time.Minute))
		},
		now: time.Now,
	}
}

// SetOTPSender thay hàm gửi mã (test).
func (s *OrgOwnershipTransferService) SetOTPSender(f func(to, orgName, fromName, otp string) error) {
	s.sendOTP = f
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

// Request: chủ tổ chức tạo (hoặc ghi đè) yêu cầu chuyển quyền cho targetID; OTP gửi tới email người nhận.
func (s *OrgOwnershipTransferService) Request(ctx context.Context, orgID, initiatorID, targetID uuid.UUID, keepAs string) (*dto.OrgOwnershipTransferDTO, error) {
	if keepAs != dto.OwnershipKeepAsAdmin && keepAs != dto.OwnershipKeepAsNone {
		return nil, ErrOwnershipTransferInvalidKeepAs
	}
	org, err := s.liveActiveOrg(ctx, orgID)
	if err != nil {
		return nil, err
	}
	if err := s.requireOwner(ctx, orgID, initiatorID); err != nil {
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
	from, err := s.users.FindUserByID(ctx, initiatorID)
	if err != nil {
		return nil, err
	}
	to, err := s.users.FindUserByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	if from == nil || to == nil {
		return nil, ErrOwnershipTransferTargetNotMember
	}
	if s.redis == nil {
		return nil, ErrDeleteOTPUnavailable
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
	key, failsKey := constants.KeyOrgOwnerTransfer(orgID.String()), constants.KeyOrgOwnerTransferFails(orgID.String())
	pipe := s.redis.TxPipeline()
	pipe.Set(ctx, key, raw, orgOwnerTransferTTL)
	pipe.Del(ctx, failsKey)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, ErrDeleteOTPUnavailable
	}
	orgName, fromName := org.Name, displayName(from)
	utils.SafeGo(func() {
		if err := s.sendOTP(email, orgName, fromName, otp); err != nil {
			log.Printf("[WARN] Failed to send ownership transfer OTP for organization %s: %v", orgID, err)
		}
	})
	return transferDTO(orgID, pending, from, to), nil
}

// Get: yêu cầu đang chờ của tổ chức. Chỉ chủ tổ chức hoặc chính người nhận thấy; người khác (và khi không có yêu cầu)
// nhận TRANSFER_NOT_FOUND.
func (s *OrgOwnershipTransferService) Get(ctx context.Context, orgID, callerID uuid.UUID) (*dto.OrgOwnershipTransferDTO, error) {
	pending, err := s.load(ctx, orgID)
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

// Cancel: chủ tổ chức (bất kỳ chủ đang hiệu lực nào) huỷ yêu cầu đang chờ. Trả về yêu cầu vừa huỷ để ghi nhật ký.
func (s *OrgOwnershipTransferService) Cancel(ctx context.Context, orgID, callerID uuid.UUID) (*dto.OrgOwnershipTransferDTO, error) {
	if err := s.requireOwner(ctx, orgID, callerID); err != nil {
		return nil, err
	}
	pending, err := s.load(ctx, orgID)
	if err != nil {
		return nil, err
	}
	key, failsKey := constants.KeyOrgOwnerTransfer(orgID.String()), constants.KeyOrgOwnerTransferFails(orgID.String())
	n, err := s.redis.Del(ctx, key).Result()
	if err != nil {
		return nil, fmt.Errorf("cancel ownership transfer: %w", err)
	}
	_ = s.redis.Del(ctx, failsKey).Err()
	if n != 1 {
		return nil, ErrOwnershipTransferNotFound
	}
	return transferDTO(orgID, *pending, nil, nil), nil
}

// claimScript: xoá key CHỈ KHI giá trị vẫn là bản đã đọc (yêu cầu mới ghi đè giữa chừng thì không dùng nhầm).
var claimScript = redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end return 0`)

// Accept: người nhận nhập OTP. Mỗi lần thử giữ một lượt bằng INCR TRƯỚC khi so mã (tối đa 5 lượt mỗi yêu cầu), so mã bằng
// hash constant-time, dùng mã một lần (compare-and-delete), rồi chuyển trong transaction có khoá. Phiên của cả hai người bị
// làm mới (user_version + marker đổi vai trò) để quyền mới có hiệu lực ngay.
func (s *OrgOwnershipTransferService) Accept(ctx context.Context, orgID, callerID uuid.UUID, otp string) (*dto.OrgOwnershipTransferDTO, error) {
	if s.redis == nil {
		return nil, ErrDeleteOTPUnavailable
	}
	key, failsKey := constants.KeyOrgOwnerTransfer(orgID.String()), constants.KeyOrgOwnerTransferFails(orgID.String())
	raw, err := s.redis.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrOwnershipTransferNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read ownership transfer: %w", err)
	}
	var pending orgOwnerTransfer
	if json.Unmarshal([]byte(raw), &pending) != nil {
		_ = s.redis.Del(ctx, key, failsKey).Err()
		return nil, ErrOwnershipTransferNotFound
	}
	// Người khác không được biết có yêu cầu, và không tiêu lượt thử của người nhận.
	if pending.To != callerID {
		return nil, ErrOwnershipTransferNotFound
	}
	if _, err := s.liveActiveOrg(ctx, orgID); err != nil {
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
		_ = s.redis.Del(ctx, key, failsKey).Err()
		return nil, ErrOwnershipTransferNotFound
	}

	tries, err := s.redis.Incr(ctx, failsKey).Result()
	if err != nil {
		return nil, fmt.Errorf("count ownership transfer attempts: %w", err)
	}
	_ = s.redis.Expire(ctx, failsKey, orgOwnerTransferTTL).Err()
	if tries > orgOwnerTransferMaxAttempts {
		_ = s.redis.Del(ctx, key, failsKey).Err()
		return nil, ErrDeleteOTPTooManyTries
	}
	if !utils.VerifyOTP(otp, pending.OTPHash, pending.Email) {
		if tries >= orgOwnerTransferMaxAttempts {
			_ = s.redis.Del(ctx, key, failsKey).Err()
			return nil, ErrDeleteOTPTooManyTries
		}
		return nil, ErrDeleteOTPInvalid
	}
	n, err := claimScript.Run(ctx, s.redis, []string{key}, raw).Int64()
	if err != nil || n != 1 {
		return nil, ErrOwnershipTransferNotFound
	}
	_ = s.redis.Del(ctx, failsKey).Err()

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
	return transferDTO(orgID, pending, from, to), nil
}

func (s *OrgOwnershipTransferService) load(ctx context.Context, orgID uuid.UUID) (*orgOwnerTransfer, error) {
	if s.redis == nil {
		return nil, ErrOwnershipTransferNotFound
	}
	raw, err := s.redis.Get(ctx, constants.KeyOrgOwnerTransfer(orgID.String())).Result()
	if errors.Is(err, redis.Nil) {
		return nil, ErrOwnershipTransferNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read ownership transfer: %w", err)
	}
	var pending orgOwnerTransfer
	if err := json.Unmarshal([]byte(raw), &pending); err != nil {
		return nil, ErrOwnershipTransferNotFound
	}
	return &pending, nil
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
