package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// OAuth 2.1 cho MCP: ứng dụng AI (Claude, ChatGPT, Cursor...) tự đăng ký (DCR, client công khai), đưa người dùng tới trang
// đồng ý trên web, đổi mã lấy token bằng PKCE S256. Token truy cập là token MCP thường (fxm_, 1 giờ) gắn với một grant, nên
// endpoint MCP xác thực y hệt token cá nhân. Refresh token (fxr_) một lần dùng, xoay vòng; dùng lại refresh token cũ hoặc mã
// đã đổi thì thu hồi cả grant.

const (
	MCPRefreshTokenPrefix = "fxr_"
	mcpOAuthCodeTTL       = 60 * time.Second
	mcpOAuthAccessTTL     = time.Hour
	mcpOAuthRefreshTTL    = 30 * 24 * time.Hour
	mcpOAuthGrantMaxAge   = 90 * 24 * time.Hour
	mcpOAuthMaxRedirects  = 5
)

// MCPOAuthError: lỗi theo RFC 6749 (error + error_description), Status là mã HTTP.
type MCPOAuthError struct {
	Status      int
	Code        string
	Description string
}

func (e *MCPOAuthError) Error() string { return e.Code + ": " + e.Description }

func oauthErr(status int, code, desc string) *MCPOAuthError {
	return &MCPOAuthError{Status: status, Code: code, Description: desc}
}

type MCPOAuthService struct {
	db     *gorm.DB
	rdb    *redis.Client
	tokens *MCPAccessTokenService
	now    func() time.Time
}

func NewMCPOAuthService(db *gorm.DB, rdb *redis.Client, tokens *MCPAccessTokenService) *MCPOAuthService {
	return &MCPOAuthService{db: db, rdb: rdb, tokens: tokens, now: time.Now}
}

func randomToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

var customSchemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]{1,40}$`)

// validRedirectURI: https (có host), http chỉ cho loopback (ứng dụng máy tính), hoặc scheme riêng của ứng dụng
// (cursor://, vscode://). Cấm fragment, javascript:, data:, file:.
func validRedirectURI(raw string) bool {
	if raw == "" || len(raw) > 512 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.Scheme == "" {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Host != ""
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	case "javascript", "data", "file", "vbscript", "blob", "about":
		return false
	}
	return customSchemeRe.MatchString(u.Scheme)
}

// RegisterClient: Dynamic Client Registration. Tên do ứng dụng tự khai, trang đồng ý hiện kèm "chưa xác minh" và host chuyển hướng.
func (s *MCPOAuthService) RegisterClient(ctx context.Context, name string, redirectURIs []string, authMethod string) (*model.MCPOAuthClient, error) {
	if authMethod != "" && authMethod != "none" {
		return nil, oauthErr(http.StatusBadRequest, "invalid_client_metadata", "only public clients (token_endpoint_auth_method=none) are supported")
	}
	if len(redirectURIs) == 0 || len(redirectURIs) > mcpOAuthMaxRedirects {
		return nil, oauthErr(http.StatusBadRequest, "invalid_redirect_uri", "1-5 redirect_uris required")
	}
	for _, r := range redirectURIs {
		if !validRedirectURI(r) {
			return nil, oauthErr(http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri must be https, loopback http, or an app scheme")
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Ứng dụng AI"
	}
	if utf8.RuneCountInString(name) > 120 {
		name = string([]rune(name)[:120])
	}
	id, err := randomToken("fxc_")
	if err != nil {
		return nil, err
	}
	client := model.MCPOAuthClient{ID: id[:36], Name: name, RedirectURIs: pq.StringArray(redirectURIs)}
	if err := s.db.WithContext(ctx).Create(&client).Error; err != nil {
		return nil, err
	}
	return &client, nil
}

// MCPAuthorizeRequest: tham số của /authorize (do trang đồng ý chuyển nguyên từ URL).
type MCPAuthorizeRequest struct {
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	ResponseType        string `json:"response_type"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	State               string `json:"state"`
	Scope               string `json:"scope"`
	Resource            string `json:"resource"`
}

// MCPAuthorizeInfo: những gì trang đồng ý cần hiện.
type MCPAuthorizeInfo struct {
	ClientName      string         `json:"client_name"`
	RedirectHost    string         `json:"redirect_host"`
	Role            string         `json:"role"`
	RoleAllowed     bool           `json:"role_allowed"`
	Scopes          []MCPScopeInfo `json:"scopes"`
	RequestedScopes []string       `json:"requested_scopes"`
}

// loadClientForRedirect kiểm client và redirect_uri khớp chính xác. Lỗi ở đây KHÔNG được chuyển hướng (chống open redirect).
func (s *MCPOAuthService) loadClientForRedirect(ctx context.Context, clientID, redirectURI string) (*model.MCPOAuthClient, error) {
	var client model.MCPOAuthClient
	if err := s.db.WithContext(ctx).First(&client, "id = ?", clientID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, oauthErr(http.StatusBadRequest, "invalid_client", "unknown client_id")
		}
		return nil, err
	}
	for _, r := range client.RedirectURIs {
		if r == redirectURI {
			return &client, nil
		}
	}
	return nil, oauthErr(http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri does not match the registered client")
}

var mcpPKCEChallengeRe = regexp.MustCompile(`^[A-Za-z0-9_-]{43,128}$`)

func (s *MCPOAuthService) validateAuthorize(ctx context.Context, req MCPAuthorizeRequest, resource string) (*model.MCPOAuthClient, error) {
	client, err := s.loadClientForRedirect(ctx, req.ClientID, req.RedirectURI)
	if err != nil {
		return nil, err
	}
	if req.ResponseType != "code" {
		return nil, oauthErr(http.StatusBadRequest, "unsupported_response_type", "response_type must be code")
	}
	if req.CodeChallengeMethod != "S256" || !mcpPKCEChallengeRe.MatchString(req.CodeChallenge) {
		return nil, oauthErr(http.StatusBadRequest, "invalid_request", "PKCE with code_challenge_method=S256 is required")
	}
	if req.Resource != "" && strings.TrimRight(req.Resource, "/") != strings.TrimRight(resource, "/") {
		return nil, oauthErr(http.StatusBadRequest, "invalid_target", "resource must be this MCP server")
	}
	if len(req.State) > 512 {
		return nil, oauthErr(http.StatusBadRequest, "invalid_request", "state too long")
	}
	return client, nil
}

// consentScopes: các phạm vi trang đồng ý được hiện và được chọn. Ứng dụng xin cụ thể (tham số scope) thì chỉ trong số đó
// (người dùng chỉ thu hẹp được); không xin gì thì mọi phạm vi của vai trò, chọn sẵn các phạm vi không nhạy cảm. Phạm vi ghi
// không bao giờ chọn sẵn, kể cả khi ứng dụng xin: người dùng phải tự tick.
func consentScopes(role, scopeParam string) (offered []MCPScopeInfo, preselected []string) {
	all := MCPScopesForRole(role)
	asked := map[string]bool{}
	for _, sc := range strings.Fields(scopeParam) {
		asked[sc] = true
	}
	for _, sc := range all {
		if asked[sc.ID] {
			offered = append(offered, sc)
			if !sc.Write {
				preselected = append(preselected, sc.ID)
			}
		}
	}
	if len(offered) == 0 {
		offered = all
		for _, sc := range all {
			if !sc.Sensitive && !sc.Write {
				preselected = append(preselected, sc.ID)
			}
		}
	}
	if offered == nil {
		offered = []MCPScopeInfo{}
	}
	if preselected == nil {
		preselected = []string{}
	}
	return offered, preselected
}

// AuthorizeInfo kiểm tham số và trả nội dung trang đồng ý cho người dùng đang đăng nhập với vai trò role.
func (s *MCPOAuthService) AuthorizeInfo(ctx context.Context, req MCPAuthorizeRequest, role, resource string) (*MCPAuthorizeInfo, error) {
	client, err := s.validateAuthorize(ctx, req, resource)
	if err != nil {
		return nil, err
	}
	role = strings.ToUpper(role)
	offered, preselected := consentScopes(role, req.Scope)
	host := req.RedirectURI
	if u, err := url.Parse(req.RedirectURI); err == nil {
		host = u.Scheme + "://" + u.Host
	}
	return &MCPAuthorizeInfo{ClientName: client.Name, RedirectHost: host, Role: role, RoleAllowed: MCPRoleAllowed(role), Scopes: offered, RequestedScopes: preselected}, nil
}

type mcpOAuthCode struct {
	ClientID      string    `json:"client_id"`
	ClientName    string    `json:"client_name"`
	RedirectURI   string    `json:"redirect_uri"`
	CodeChallenge string    `json:"code_challenge"`
	UserID        uuid.UUID `json:"user_id"`
	Role          string    `json:"role"`
	Scopes        []string  `json:"scopes"`
}

func mcpOAuthCodeKey(code string) string {
	sum := sha256.Sum256([]byte(code))
	return "mcp_oauth_code:" + hex.EncodeToString(sum[:])
}

func redirectWith(redirectURI string, params map[string]string) string {
	u, _ := url.Parse(redirectURI)
	q := u.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Approve: người dùng bấm "Cho phép" với các phạm vi đã chọn (chỉ được thu hẹp). Trả URL chuyển hướng kèm mã.
// shownRole là vai trò trang đồng ý đã hiện cho người dùng; phải trùng vai trò đang hoạt động (đổi vai ở tab khác giữa
// chừng thì từ chối, không cấp quyền theo vai trò người dùng không nhìn thấy).
func (s *MCPOAuthService) Approve(ctx context.Context, req MCPAuthorizeRequest, userID uuid.UUID, role, shownRole string, scopes []string, issuer, resource string) (string, error) {
	client, err := s.validateAuthorize(ctx, req, resource)
	if err != nil {
		return "", err
	}
	role = strings.ToUpper(role)
	if !MCPRoleAllowed(role) {
		return "", ErrMCPRoleNotAllowed
	}
	if !strings.EqualFold(shownRole, role) {
		return "", ErrMCPRoleChanged
	}
	norm, ok := normalizeMCPScopes(role, scopes)
	if !ok {
		return "", ErrMCPInvalidScopes
	}
	offered, _ := consentScopes(role, req.Scope)
	allowed := map[string]bool{}
	for _, sc := range offered {
		allowed[sc.ID] = true
	}
	for _, sc := range norm {
		if !allowed[sc] {
			return "", ErrMCPInvalidScopes // chỉ được thu hẹp so với phạm vi ứng dụng xin
		}
	}
	has, err := s.tokens.userHasActiveSystemRole(ctx, userID, role)
	if err != nil {
		return "", err
	}
	if !has {
		return "", ErrMCPRoleNotAllowed
	}
	code, err := randomToken("")
	if err != nil {
		return "", err
	}
	payload, _ := json.Marshal(mcpOAuthCode{ClientID: client.ID, ClientName: client.Name, RedirectURI: req.RedirectURI,
		CodeChallenge: req.CodeChallenge, UserID: userID, Role: role, Scopes: norm})
	if err := s.rdb.Set(ctx, mcpOAuthCodeKey(code), payload, mcpOAuthCodeTTL).Err(); err != nil {
		return "", err
	}
	return redirectWith(req.RedirectURI, map[string]string{"code": code, "state": req.State, "iss": issuer}), nil
}

// Deny: người dùng bấm "Từ chối". Chỉ chuyển hướng khi client + redirect_uri hợp lệ.
func (s *MCPOAuthService) Deny(ctx context.Context, req MCPAuthorizeRequest, issuer string) (string, error) {
	if _, err := s.loadClientForRedirect(ctx, req.ClientID, req.RedirectURI); err != nil {
		return "", err
	}
	return redirectWith(req.RedirectURI, map[string]string{"error": "access_denied", "state": req.State, "iss": issuer}), nil
}
