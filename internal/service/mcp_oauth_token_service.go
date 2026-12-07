package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// MCPTokenResponse: thân phản hồi của /token (RFC 6749 §5.1).
type MCPTokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

func mcpUsedCodeKey(code string) string { return mcpOAuthCodeKey(code) + ":used" }

func pkceS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

var errInvalidGrant = oauthErr(http.StatusBadRequest, "invalid_grant", "authorization code or refresh token is invalid, expired or already used")

// ExchangeCode: grant_type=authorization_code. Mã một lần dùng (GETDEL); mã đã dùng mà bị gửi lại thì thu hồi grant đã cấp.
func (s *MCPOAuthService) ExchangeCode(ctx context.Context, clientID, code, redirectURI, verifier, resource, mcpResource string) (*MCPTokenResponse, error) {
	if code == "" || clientID == "" {
		return nil, oauthErr(http.StatusBadRequest, "invalid_request", "code and client_id are required")
	}
	raw, err := s.rdb.GetDel(ctx, mcpOAuthCodeKey(code)).Bytes()
	if errors.Is(err, redis.Nil) {
		if grantID, gErr := s.rdb.Get(ctx, mcpUsedCodeKey(code)).Result(); gErr == nil {
			if id, pErr := uuid.Parse(grantID); pErr == nil {
				if rErr := s.revokeGrantByID(ctx, id); rErr != nil {
					return nil, rErr // không báo "đã xử lý" khi chưa thu hồi được grant bị lộ mã
				}
			}
		}
		return nil, errInvalidGrant
	}
	if err != nil {
		return nil, err
	}
	var c mcpOAuthCode
	if json.Unmarshal(raw, &c) != nil {
		return nil, errInvalidGrant
	}
	if c.ClientID != clientID || c.RedirectURI != redirectURI {
		return nil, errInvalidGrant
	}
	if len(verifier) < 43 || len(verifier) > 128 || subtle.ConstantTimeCompare([]byte(pkceS256(verifier)), []byte(c.CodeChallenge)) != 1 {
		return nil, oauthErr(http.StatusBadRequest, "invalid_grant", "PKCE verification failed")
	}
	if resource != "" && strings.TrimRight(resource, "/") != strings.TrimRight(mcpResource, "/") {
		return nil, oauthErr(http.StatusBadRequest, "invalid_target", "resource must be this MCP server")
	}
	if !s.ownerStillValid(ctx, c.UserID, c.Role) {
		return nil, errInvalidGrant
	}
	refresh, err := randomToken(MCPRefreshTokenPrefix)
	if err != nil {
		return nil, err
	}
	now := s.now()
	grant := model.MCPOAuthGrant{UserID: c.UserID, ClientID: c.ClientID, ClientName: c.ClientName, Role: c.Role,
		Scopes: pq.StringArray(c.Scopes), RefreshHash: hashMCPToken(refresh), RefreshExpiresAt: now.Add(mcpOAuthRefreshTTL),
		AbsoluteExpiresAt: now.Add(mcpOAuthGrantMaxAge), LastUsedAt: &now}
	var access string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&grant).Error; err != nil {
			return err
		}
		if err := s.capGrants(tx, c.UserID); err != nil {
			return err
		}
		var aErr error
		access, aErr = s.issueAccessToken(tx, &grant)
		return aErr
	})
	if err != nil {
		return nil, err
	}
	s.rdb.Set(ctx, mcpUsedCodeKey(code), grant.ID.String(), 10*time.Minute)
	return &MCPTokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(mcpOAuthAccessTTL.Seconds()),
		RefreshToken: refresh, Scope: strings.Join(c.Scopes, " ")}, nil
}

// MCPMaxActiveGrants: số ứng dụng OAuth đang kết nối tối đa mỗi người dùng; vượt thì ngắt ứng dụng cũ nhất.
const MCPMaxActiveGrants = 20

// capGrants giữ tối đa MCPMaxActiveGrants grant còn hiệu lực của người dùng (thu hồi grant cũ nhất và token của nó).
func (s *MCPOAuthService) capGrants(tx *gorm.DB, userID uuid.UUID) error {
	var ids []uuid.UUID
	if err := tx.Model(&model.MCPOAuthGrant{}).Where("user_id = ? AND revoked_at IS NULL", userID).
		Order("created_at DESC").Offset(MCPMaxActiveGrants).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := revokeGrantTx(tx, id, s.now()); err != nil {
			return err
		}
	}
	return nil
}

// issueAccessToken tạo token truy cập 1 giờ (không quá hạn tuyệt đối của grant).
func (s *MCPOAuthService) issueAccessToken(tx *gorm.DB, g *model.MCPOAuthGrant) (string, error) {
	raw, err := newMCPTokenPlaintext()
	if err != nil {
		return "", err
	}
	exp := s.now().Add(mcpOAuthAccessTTL)
	if exp.After(g.AbsoluteExpiresAt) {
		exp = g.AbsoluteExpiresAt
	}
	tok := model.MCPAccessToken{UserID: g.UserID, Name: g.ClientName, Role: g.Role, TokenPrefix: mcpTokenHint(raw),
		TokenHash: hashMCPToken(raw), Scopes: g.Scopes, ExpiresAt: &exp, GrantID: &g.ID}
	return raw, tx.Create(&tok).Error
}

// ownerStillValid: tài khoản còn hoạt động và còn giữ vai trò.
func (s *MCPOAuthService) ownerStillValid(ctx context.Context, userID uuid.UUID, role string) bool {
	var active int64
	if s.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ? AND is_active = ? AND locked_at IS NULL AND self_deleted_at IS NULL", userID, true).
		Count(&active).Error != nil || active == 0 {
		return false
	}
	has, err := s.tokens.userHasActiveSystemRole(ctx, userID, role)
	return err == nil && has && MCPRoleAllowed(role)
}

// Refresh: grant_type=refresh_token. Xoay vòng refresh token; gửi lại refresh token vừa bị thay thì thu hồi cả grant.
func (s *MCPOAuthService) Refresh(ctx context.Context, clientID, refresh string) (*MCPTokenResponse, error) {
	if !strings.HasPrefix(refresh, MCPRefreshTokenPrefix) || clientID == "" {
		return nil, errInvalidGrant
	}
	h := hashMCPToken(refresh)
	now := s.now()
	var grant model.MCPOAuthGrant
	err := s.db.WithContext(ctx).Where("refresh_hash = ? AND revoked_at IS NULL", h).First(&grant).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var reused model.MCPOAuthGrant
		if s.db.WithContext(ctx).Where("prev_refresh_hash = ? AND revoked_at IS NULL", h).First(&reused).Error == nil {
			// refresh token đã dùng bị gửi lại: coi như bị lộ
			if rErr := s.revokeGrantByID(ctx, reused.ID); rErr != nil {
				return nil, rErr
			}
		}
		return nil, errInvalidGrant
	}
	if err != nil {
		return nil, err
	}
	if grant.ClientID != clientID || now.After(grant.RefreshExpiresAt) || now.After(grant.AbsoluteExpiresAt) {
		return nil, errInvalidGrant
	}
	if !s.ownerStillValid(ctx, grant.UserID, grant.Role) {
		return nil, errInvalidGrant
	}
	next, err := randomToken(MCPRefreshTokenPrefix)
	if err != nil {
		return nil, err
	}
	var access string
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.MCPOAuthGrant{}).Where("id = ? AND refresh_hash = ? AND revoked_at IS NULL", grant.ID, h).
			Updates(map[string]interface{}{"refresh_hash": hashMCPToken(next), "prev_refresh_hash": h,
				"refresh_expires_at": now.Add(mcpOAuthRefreshTTL), "last_used_at": now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 { // hai request refresh song song: chỉ một thắng
			return errInvalidGrant
		}
		// Mỗi lần refresh tạo một token truy cập mới: xoá các token đã hết hạn của grant để bảng không phình mãi
		// (nhật ký gọi tool giữ theo grant_id nên không mất).
		if err := tx.Where("grant_id = ? AND expires_at < ?", grant.ID, now).Delete(&model.MCPAccessToken{}).Error; err != nil {
			return err
		}
		var aErr error
		access, aErr = s.issueAccessToken(tx, &grant)
		return aErr
	})
	if err != nil {
		return nil, err
	}
	return &MCPTokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(mcpOAuthAccessTTL.Seconds()),
		RefreshToken: next, Scope: strings.Join(grant.Scopes, " ")}, nil
}

// revokeGrantTx thu hồi grant và mọi token truy cập của nó trong transaction tx.
func revokeGrantTx(tx *gorm.DB, id uuid.UUID, now time.Time) error {
	if err := tx.Model(&model.MCPOAuthGrant{}).Where("id = ? AND revoked_at IS NULL", id).Update("revoked_at", now).Error; err != nil {
		return err
	}
	return tx.Model(&model.MCPAccessToken{}).Where("grant_id = ? AND revoked_at IS NULL", id).Update("revoked_at", now).Error
}

// revokeGrantByID thu hồi grant và mọi token truy cập của nó (một transaction; lỗi được trả về, không nuốt).
func (s *MCPOAuthService) revokeGrantByID(ctx context.Context, id uuid.UUID) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return revokeGrantTx(tx, id, s.now()) })
}

// RevokeToken: /revoke (RFC 7009). Nhận token truy cập hoặc refresh token; token lạ vẫn là thành công, chỉ lỗi DB trả về.
func (s *MCPOAuthService) RevokeToken(ctx context.Context, token string) error {
	h := hashMCPToken(strings.TrimSpace(token))
	var grant model.MCPOAuthGrant
	err := s.db.WithContext(ctx).Where("refresh_hash = ?", h).First(&grant).Error
	if err == nil {
		return s.revokeGrantByID(ctx, grant.ID)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return s.db.WithContext(ctx).Model(&model.MCPAccessToken{}).Where("token_hash = ? AND grant_id IS NOT NULL AND revoked_at IS NULL", h).
		Update("revoked_at", s.now()).Error
}

// ListGrants: các ứng dụng đang được kết nối của người dùng (trang Kết nối AI).
func (s *MCPOAuthService) ListGrants(ctx context.Context, userID uuid.UUID) ([]model.MCPOAuthGrant, error) {
	var out []model.MCPOAuthGrant
	err := s.db.WithContext(ctx).Where("user_id = ? AND revoked_at IS NULL AND absolute_expires_at > ? AND refresh_expires_at > ?", userID, s.now(), s.now()).
		Order("created_at DESC").Find(&out).Error
	return out, err
}

// RevokeGrant: người dùng ngắt kết nối một ứng dụng. Grant của người khác trả not found.
func (s *MCPOAuthService) RevokeGrant(ctx context.Context, userID, grantID uuid.UUID) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.MCPOAuthGrant{}).Where("id = ? AND user_id = ? AND revoked_at IS NULL", grantID, userID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrMCPTokenNotFound
	}
	return s.revokeGrantByID(ctx, grantID)
}

// RevokeAllGrants: ngắt mọi ứng dụng của người dùng trong một transaction; trả số ứng dụng đã ngắt.
func (s *MCPOAuthService) RevokeAllGrants(ctx context.Context, userID uuid.UUID) (int, error) {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&model.MCPOAuthGrant{}).Where("user_id = ? AND revoked_at IS NULL", userID).Pluck("id", &ids).Error; err != nil {
			return err
		}
		for _, id := range ids {
			if err := revokeGrantTx(tx, id, s.now()); err != nil {
				return err
			}
		}
		return nil
	})
	return len(ids), err
}
