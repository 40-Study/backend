package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// Token MCP cá nhân: "fxm_" + base64url(32 byte ngẫu nhiên). Bản rõ chỉ trả MỘT lần lúc tạo; DB giữ SHA-256.
const (
	MCPTokenPrefix        = "fxm_"
	mcpTokenRandomBytes   = 32
	MCPMaxActiveTokens    = 10
	mcpLastUsedResolution = time.Minute // không ghi last_used_at mỗi lời gọi, chỉ khi đã cũ hơn mức này
	mcpTokenNameMax       = 80
)

// Thời hạn được chọn (ngày). Không có "vĩnh viễn": token rò rỉ phải tự chết.
var MCPTokenExpiryDays = []int{7, 30, 90, 365}

var (
	ErrMCPRoleNotAllowed = apperr.ForbiddenCode("ERR_MCP_ROLE_NOT_ALLOWED", "Vai trò hiện tại không tạo được token kết nối AI. Hãy chuyển sang vai trò học sinh, phụ huynh hoặc giáo viên.")
	ErrMCPInvalidScopes  = apperr.BadRequestCode("ERR_MCP_INVALID_SCOPES", "Hãy chọn ít nhất một quyền hợp lệ với vai trò của bạn.")
	ErrMCPInvalidName    = apperr.BadRequestCode("ERR_MCP_INVALID_NAME", "Tên token cần từ 1 đến 80 ký tự.")
	ErrMCPInvalidExpiry  = apperr.BadRequestCode("ERR_MCP_INVALID_EXPIRY", "Thời hạn token không hợp lệ.")
	ErrMCPTooManyTokens  = apperr.ConflictCode("ERR_MCP_TOO_MANY_TOKENS", "Bạn đã có 10 token đang hoạt động. Hãy thu hồi bớt token không dùng.")
	ErrMCPRoleChanged    = apperr.ConflictCode("ERR_MCP_ROLE_CHANGED", "Vai trò đang dùng đã thay đổi. Hãy tải lại trang và xác nhận lại.")
	ErrMCPTokenNotFound  = &apperr.KnownError{Status: http.StatusNotFound, Code: "ERR_MCP_TOKEN_NOT_FOUND", Message: "Không tìm thấy token."}
	// ErrMCPUnauthorized: token sai/hết hạn/thu hồi/chủ bị khoá/mất vai trò. Một lỗi chung để không lộ lý do cho bên ngoài.
	ErrMCPUnauthorized = errors.New("mcp: unauthorized")
)

// MCPAccessTokenService: tạo, liệt kê, thu hồi token và xác thực token cho endpoint MCP.
type MCPAccessTokenService struct {
	db  *gorm.DB
	now func() time.Time
}

func NewMCPAccessTokenService(db *gorm.DB) *MCPAccessTokenService {
	return &MCPAccessTokenService{db: db, now: time.Now}
}

// CreateMCPTokenInput: dữ liệu tạo token (vai trò lấy từ phiên đăng nhập, không do client gửi).
type CreateMCPTokenInput struct {
	Name       string
	Scopes     []string
	ExpiryDays int
}

// CreatedMCPToken: token vừa tạo kèm bản rõ (chỉ trả một lần).
type CreatedMCPToken struct {
	Token     model.MCPAccessToken
	Plaintext string
}

func hashMCPToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func newMCPTokenPlaintext() (string, error) {
	buf := make([]byte, mcpTokenRandomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return MCPTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// mcpTokenHint: phần hiển thị được của token (đầu + đuôi), đủ để người dùng nhận ra token nào.
func mcpTokenHint(raw string) string {
	return raw[:len(MCPTokenPrefix)+4] + "…" + raw[len(raw)-4:]
}

// userHasActiveSystemRole: người dùng còn giữ vai trò hệ thống này (đang active) không.
func (s *MCPAccessTokenService) userHasActiveSystemRole(ctx context.Context, userID uuid.UUID, role string) (bool, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("user_system_roles usr").
		Joins("JOIN system_roles sr ON sr.id = usr.system_role_id").
		Where("usr.user_id = ? AND usr.status = ? AND UPPER(sr.name) = ?", userID, model.UserSystemRoleStatusActive, role).
		Count(&n).Error
	return n > 0, err
}

// Create tạo token cho vai trò đang hoạt động của người dùng. Phạm vi phải là tập con các phạm vi của vai trò đó.
func (s *MCPAccessTokenService) Create(ctx context.Context, userID uuid.UUID, activeRole string, in CreateMCPTokenInput) (*CreatedMCPToken, error) {
	role := strings.ToUpper(strings.TrimSpace(activeRole))
	if !MCPRoleAllowed(role) {
		return nil, ErrMCPRoleNotAllowed
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > mcpTokenNameMax {
		return nil, ErrMCPInvalidName
	}
	scopes, ok := normalizeMCPScopes(role, in.Scopes)
	if !ok {
		return nil, ErrMCPInvalidScopes
	}
	validExpiry := false
	for _, d := range MCPTokenExpiryDays {
		validExpiry = validExpiry || d == in.ExpiryDays
	}
	if !validExpiry {
		return nil, ErrMCPInvalidExpiry
	}
	// Vai trò trong JWT có thể đã bị thu hồi sau khi đăng nhập: kiểm lại ở DB.
	has, err := s.userHasActiveSystemRole(ctx, userID, role)
	if err != nil {
		return nil, err
	}
	if !has {
		return nil, ErrMCPRoleNotAllowed
	}
	raw, err := newMCPTokenPlaintext()
	if err != nil {
		return nil, err
	}
	now := s.now()
	expires := now.Add(time.Duration(in.ExpiryDays) * 24 * time.Hour)
	tok := model.MCPAccessToken{
		UserID: userID, Name: name, Role: role, TokenPrefix: mcpTokenHint(raw), TokenHash: hashMCPToken(raw),
		Scopes: pq.StringArray(scopes), ExpiresAt: &expires,
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Khoá hàng người dùng để hai request tạo song song không cùng vượt giới hạn 10 token.
		if err := tx.Exec("SELECT 1 FROM users WHERE id = ? FOR UPDATE", userID).Error; err != nil {
			return err
		}
		var active int64
		if err := tx.Model(&model.MCPAccessToken{}).
			Where("user_id = ? AND grant_id IS NULL AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", userID, now).
			Count(&active).Error; err != nil {
			return err
		}
		if active >= MCPMaxActiveTokens {
			return ErrMCPTooManyTokens
		}
		return tx.Create(&tok).Error
	})
	if err != nil {
		return nil, err
	}
	return &CreatedMCPToken{Token: tok, Plaintext: raw}, nil
}

// List: token còn hiệu lực của người dùng (mới nhất trước). Token đã thu hồi/hết hạn không hiện nữa.
func (s *MCPAccessTokenService) List(ctx context.Context, userID uuid.UUID) ([]model.MCPAccessToken, error) {
	var out []model.MCPAccessToken
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND grant_id IS NULL AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", userID, s.now()).
		Order("created_at DESC").Find(&out).Error
	return out, err
}

// Revoke thu hồi token của chính người dùng. Token của người khác trả not found (không lộ là có tồn tại).
func (s *MCPAccessTokenService) Revoke(ctx context.Context, userID, tokenID uuid.UUID) error {
	res := s.db.WithContext(ctx).Model(&model.MCPAccessToken{}).
		Where("id = ? AND user_id = ? AND grant_id IS NULL AND revoked_at IS NULL", tokenID, userID).
		Update("revoked_at", s.now())
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrMCPTokenNotFound
	}
	return nil
}

// RevokeAll thu hồi mọi token của người dùng (nút "Ngắt tất cả"). Trả số token đã thu hồi.
func (s *MCPAccessTokenService) RevokeAll(ctx context.Context, userID uuid.UUID) (int64, error) {
	res := s.db.WithContext(ctx).Model(&model.MCPAccessToken{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).Update("revoked_at", s.now())
	return res.RowsAffected, res.Error
}

// RecentCalls: các lời gọi tool gần nhất của một token cá nhân hoặc một ứng dụng OAuth (grant) của chính người dùng.
func (s *MCPAccessTokenService) RecentCalls(ctx context.Context, userID, id uuid.UUID, limit int) ([]model.MCPToolCallLog, error) {
	var tokens, grants int64
	if err := s.db.WithContext(ctx).Model(&model.MCPAccessToken{}).Where("id = ? AND user_id = ? AND grant_id IS NULL", id, userID).Count(&tokens).Error; err != nil {
		return nil, err
	}
	if tokens == 0 {
		if err := s.db.WithContext(ctx).Model(&model.MCPOAuthGrant{}).Where("id = ? AND user_id = ?", id, userID).Count(&grants).Error; err != nil {
			return nil, err
		}
	}
	q := s.db.WithContext(ctx).Order("created_at DESC").Limit(limit)
	switch {
	case tokens > 0:
		q = q.Where("token_id = ?", id)
	case grants > 0:
		q = q.Where("grant_id = ?", id)
	default:
		return nil, ErrMCPTokenNotFound
	}
	var out []model.MCPToolCallLog
	return out, q.Find(&out).Error
}

// MCPPrincipal: danh tính của một request MCP đã xác thực.
type MCPPrincipal struct {
	TokenID uuid.UUID
	GrantID *uuid.UUID // token cấp qua OAuth
	UserID  uuid.UUID
	Role    string
	Scopes  []string
}

// HasScope: token có phạm vi này không.
func (p MCPPrincipal) HasScope(scope string) bool {
	for _, s := range p.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// Authenticate xác thực token Bearer cho MỖI request MCP (không cache: thu hồi có hiệu lực ngay). Kiểm theo thứ tự:
// định dạng -> token tồn tại, chưa thu hồi, chưa hết hạn -> chủ tài khoản còn hoạt động (không khoá, không xoá) -> chủ
// còn giữ vai trò gắn với token. Mọi thất bại đều là ErrMCPUnauthorized.
func (s *MCPAccessTokenService) Authenticate(ctx context.Context, raw string) (*MCPPrincipal, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, MCPTokenPrefix) || len(raw) < len(MCPTokenPrefix)+40 || len(raw) > 128 {
		return nil, ErrMCPUnauthorized
	}
	now := s.now()
	var tok model.MCPAccessToken
	err := s.db.WithContext(ctx).
		Where("token_hash = ? AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)", hashMCPToken(raw), now).
		First(&tok).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrMCPUnauthorized
	}
	if err != nil {
		return nil, err
	}
	var active int64
	if err := s.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ? AND is_active = ? AND locked_at IS NULL AND self_deleted_at IS NULL", tok.UserID, true).
		Count(&active).Error; err != nil {
		return nil, err
	}
	if active == 0 {
		return nil, ErrMCPUnauthorized
	}
	has, err := s.userHasActiveSystemRole(ctx, tok.UserID, tok.Role)
	if err != nil {
		return nil, err
	}
	if !has || !MCPRoleAllowed(tok.Role) {
		return nil, ErrMCPUnauthorized
	}
	// Ghi lần dùng gần nhất, thưa (mỗi phút một lần) để không ghi DB mỗi lời gọi.
	s.db.WithContext(ctx).Model(&model.MCPAccessToken{}).
		Where("id = ? AND (last_used_at IS NULL OR last_used_at < ?)", tok.ID, now.Add(-mcpLastUsedResolution)).
		Update("last_used_at", now)
	return &MCPPrincipal{TokenID: tok.ID, GrantID: tok.GrantID, UserID: tok.UserID, Role: tok.Role, Scopes: []string(tok.Scopes)}, nil
}

// LogCall ghi nhật ký một lời gọi tool (chỉ tên tool + kết quả). Lỗi ghi log không làm hỏng lời gọi.
func (s *MCPAccessTokenService) LogCall(ctx context.Context, p *MCPPrincipal, tool string, ok bool, errorCode string) {
	if len(tool) > 64 {
		tool = tool[:64]
	}
	db := s.db.WithContext(ctx)
	if err := db.Create(&model.MCPToolCallLog{TokenID: p.TokenID, GrantID: p.GrantID, UserID: p.UserID, Tool: tool, OK: ok, ErrorCode: errorCode}).Error; err != nil {
		log.Printf("[MCP] ghi nhật ký gọi tool lỗi: %v", err)
		return
	}
	// Giữ nhật ký 90 ngày: xoá dòng cũ của chính người dùng này (có index user_id).
	db.Where("user_id = ? AND created_at < ?", p.UserID, s.now().Add(-mcpCallLogRetention)).Delete(&model.MCPToolCallLog{})
}

const mcpCallLogRetention = 90 * 24 * time.Hour
