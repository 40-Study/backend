package handler

import (
	"errors"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

// MCPOAuthHandler: máy chủ uỷ quyền OAuth 2.1 cho MCP (metadata RFC 8414/9728, DCR RFC 7591, token, revoke) và API
// của trang đồng ý trên web.
type MCPOAuthHandler struct {
	oauth *service.MCPOAuthService
	urls  MCPURLs
}

// MCPURLs: các URL công khai suy từ cấu hình (hoặc request khi dev).
type MCPURLs struct {
	Base     func(c *fiber.Ctx) string // issuer, vd https://api.fortex.ai.vn
	Frontend string                    // web, nơi có trang đồng ý /oauth/authorize
}

func (u MCPURLs) Resource(c *fiber.Ctx) string { return u.Base(c) + "/api/mcp" }

// ResourceMetadata: URL Protected Resource Metadata của endpoint MCP (đặt trong WWW-Authenticate khi 401).
func (u MCPURLs) ResourceMetadata(c *fiber.Ctx) string {
	return u.Base(c) + "/.well-known/oauth-protected-resource/api/mcp"
}

func NewMCPOAuthHandler(oauth *service.MCPOAuthService, urls MCPURLs) *MCPOAuthHandler {
	return &MCPOAuthHandler{oauth: oauth, urls: urls}
}

func scopeIDs() []string {
	return []string{service.MCPScopeCourses, service.MCPScopeLearning, service.MCPScopeChildren,
		service.MCPScopeTeaching, service.MCPScopeTuition, service.MCPScopeFinance}
}

// ProtectedResource handles GET /.well-known/oauth-protected-resource[/api/mcp] (RFC 9728).
func (h *MCPOAuthHandler) ProtectedResource(c *fiber.Ctx) error {
	c.Set(fiber.HeaderAccessControlAllowOrigin, "*")
	return c.JSON(fiber.Map{
		"resource":                 h.urls.Resource(c),
		"authorization_servers":    []string{h.urls.Base(c)},
		"scopes_supported":         scopeIDs(),
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "ForteX",
	})
}

// AuthorizationServer handles GET /.well-known/oauth-authorization-server (RFC 8414).
func (h *MCPOAuthHandler) AuthorizationServer(c *fiber.Ctx) error {
	base := h.urls.Base(c)
	c.Set(fiber.HeaderAccessControlAllowOrigin, "*")
	return c.JSON(fiber.Map{
		"issuer":                                         base,
		"authorization_endpoint":                         strings.TrimRight(h.urls.Frontend, "/") + "/oauth/authorize",
		"token_endpoint":                                 base + "/api/oauth/token",
		"registration_endpoint":                          base + "/api/oauth/register",
		"revocation_endpoint":                            base + "/api/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               scopeIDs(),
		"authorization_response_iss_parameter_supported": true,
	})
}

func oauthFail(c *fiber.Ctx, err error) error {
	var oe *service.MCPOAuthError
	if errors.As(err, &oe) {
		return c.Status(oe.Status).JSON(fiber.Map{"error": oe.Code, "error_description": oe.Description})
	}
	log.Printf("[MCP-OAuth] %s %s: %v", c.Method(), c.Path(), err)
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "server_error", "error_description": "internal error"})
}

// Register handles POST /api/oauth/register (Dynamic Client Registration).
func (h *MCPOAuthHandler) Register(c *fiber.Ctx) error {
	var body struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if err := c.BodyParser(&body); err != nil {
		return oauthFail(c, &service.MCPOAuthError{Status: fiber.StatusBadRequest, Code: "invalid_client_metadata", Description: "invalid JSON body"})
	}
	client, err := h.oauth.RegisterClient(c.Context(), body.ClientName, body.RedirectURIs, body.TokenEndpointAuthMethod)
	if err != nil {
		return oauthFail(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"client_id": client.ID, "client_name": client.Name, "redirect_uris": client.RedirectURIs,
		"client_id_issued_at":        client.CreatedAt.Unix(),
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"},
	})
}

// Token handles POST /api/oauth/token (application/x-www-form-urlencoded hoặc JSON).
func (h *MCPOAuthHandler) Token(c *fiber.Ctx) error {
	var body struct {
		GrantType    string `json:"grant_type" form:"grant_type"`
		Code         string `json:"code" form:"code"`
		RedirectURI  string `json:"redirect_uri" form:"redirect_uri"`
		ClientID     string `json:"client_id" form:"client_id"`
		CodeVerifier string `json:"code_verifier" form:"code_verifier"`
		RefreshToken string `json:"refresh_token" form:"refresh_token"`
		Resource     string `json:"resource" form:"resource"`
	}
	if err := c.BodyParser(&body); err != nil {
		return oauthFail(c, &service.MCPOAuthError{Status: fiber.StatusBadRequest, Code: "invalid_request", Description: "invalid body"})
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	c.Set("Pragma", "no-cache")
	var (
		res *service.MCPTokenResponse
		err error
	)
	switch body.GrantType {
	case "authorization_code":
		res, err = h.oauth.ExchangeCode(c.Context(), body.ClientID, body.Code, body.RedirectURI, body.CodeVerifier, body.Resource, h.urls.Resource(c))
	case "refresh_token":
		res, err = h.oauth.Refresh(c.Context(), body.ClientID, body.RefreshToken)
	default:
		err = &service.MCPOAuthError{Status: fiber.StatusBadRequest, Code: "unsupported_grant_type", Description: "grant_type must be authorization_code or refresh_token"}
	}
	if err != nil {
		return oauthFail(c, err)
	}
	return c.JSON(res)
}

// Revoke handles POST /api/oauth/revoke (RFC 7009): luôn 200.
func (h *MCPOAuthHandler) Revoke(c *fiber.Ctx) error {
	var body struct {
		Token string `json:"token" form:"token"`
	}
	_ = c.BodyParser(&body)
	if body.Token != "" {
		if err := h.oauth.RevokeToken(c.Context(), body.Token); err != nil {
			return oauthFail(c, err) // 500 server_error để client thử lại, không báo đã thu hồi
		}
	}
	return c.SendStatus(fiber.StatusOK)
}

type mcpDecisionBody struct {
	service.MCPAuthorizeRequest
	Approve bool     `json:"approve"`
	Scopes  []string `json:"scopes"`
	// Role: vai trò trang đồng ý đã hiện (AuthorizeInfo.role); phải trùng vai trò đang hoạt động.
	Role string `json:"role"`
}

// AuthorizeInfo handles GET /api/oauth/authorize/info?<tham số authorize> (đã đăng nhập web).
func (h *MCPOAuthHandler) AuthorizeInfo(c *fiber.Ctx) error {
	if _, ok := liveGameUser(c); !ok {
		return nil
	}
	req := service.MCPAuthorizeRequest{
		ClientID: c.Query("client_id"), RedirectURI: c.Query("redirect_uri"), ResponseType: c.Query("response_type"),
		CodeChallenge: c.Query("code_challenge"), CodeChallengeMethod: c.Query("code_challenge_method"),
		State: c.Query("state"), Scope: c.Query("scope"), Resource: c.Query("resource"),
	}
	info, err := h.oauth.AuthorizeInfo(c.Context(), req, mcpActiveRole(c), h.urls.Resource(c))
	if err != nil {
		return consentFail(c, err)
	}
	return liveGameOK(c, info)
}

// Decision handles POST /api/oauth/authorize/decision (đã đăng nhập web): trả URL để trình duyệt chuyển về ứng dụng.
func (h *MCPOAuthHandler) Decision(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	var body mcpDecisionBody
	if err := c.BodyParser(&body); err != nil {
		return liveGameFail(c, fiber.StatusBadRequest, "ERR_VALIDATION", "Dữ liệu gửi lên không hợp lệ.")
	}
	var (
		redirect string
		err      error
	)
	if body.Approve {
		redirect, err = h.oauth.Approve(c.Context(), body.MCPAuthorizeRequest, userID, mcpActiveRole(c), body.Role, body.Scopes, h.urls.Base(c), h.urls.Resource(c))
	} else {
		redirect, err = h.oauth.Deny(c.Context(), body.MCPAuthorizeRequest, h.urls.Base(c))
	}
	if err != nil {
		return consentFail(c, err)
	}
	return liveGameOK(c, fiber.Map{"redirect_to": redirect})
}

// consentFail: lỗi cho trang đồng ý (dạng lỗi chung của web, kèm mã OAuth để trang hiện câu phù hợp).
func consentFail(c *fiber.Ctx, err error) error {
	var oe *service.MCPOAuthError
	if errors.As(err, &oe) {
		return liveGameFail(c, fiber.StatusBadRequest, "OAUTH_"+strings.ToUpper(oe.Code), "Yêu cầu kết nối không hợp lệ hoặc đã hết hạn. Hãy thử kết nối lại từ ứng dụng AI.")
	}
	return mcpFail(c, err)
}

// ListApps handles GET /api/me/mcp/apps: ứng dụng đang được kết nối qua OAuth.
func (h *MCPOAuthHandler) ListApps(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	items, err := h.oauth.ListGrants(c.Context(), userID)
	if err != nil {
		return mcpFail(c, err)
	}
	if items == nil {
		items = []model.MCPOAuthGrant{}
	}
	return liveGameOK(c, items)
}

// RevokeApp handles DELETE /api/me/mcp/apps/:id.
func (h *MCPOAuthHandler) RevokeApp(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return mcpFail(c, service.ErrMCPTokenNotFound)
	}
	if err := h.oauth.RevokeGrant(c.Context(), userID, id); err != nil {
		return mcpFail(c, err)
	}
	return liveGameOK(c, fiber.Map{"revoked": true})
}
