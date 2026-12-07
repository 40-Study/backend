package handler

import (
	"errors"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
)

// MCPTokenHandler: trang "Kết nối AI" (người dùng đã đăng nhập web) quản lý token MCP của chính mình.
type MCPTokenHandler struct {
	tokens    *service.MCPAccessTokenService
	oauth     *service.MCPOAuthService
	publicURL func(c *fiber.Ctx) string // URL công khai của endpoint MCP
}

func NewMCPTokenHandler(tokens *service.MCPAccessTokenService, oauth *service.MCPOAuthService, publicURL func(c *fiber.Ctx) string) *MCPTokenHandler {
	return &MCPTokenHandler{tokens: tokens, oauth: oauth, publicURL: publicURL}
}

func mcpFail(c *fiber.Ctx, err error) error {
	var known *apperr.KnownError
	if errors.As(err, &known) {
		return liveGameFail(c, known.Status, known.Code, known.Message)
	}
	log.Printf("[ERROR] %s %s: %v", c.Method(), c.Path(), err)
	return liveGameFail(c, fiber.StatusInternalServerError, "ERR_INTERNAL", internalErrorMessage)
}

func mcpActiveRole(c *fiber.Ctx) string {
	role, _ := c.Locals("active_role").(string)
	return strings.ToUpper(role)
}

// Config handles GET /api/me/mcp/config: vai trò hiện tại có tạo token được không, các quyền được chọn, thời hạn, URL.
func (h *MCPTokenHandler) Config(c *fiber.Ctx) error {
	if _, ok := liveGameUser(c); !ok {
		return nil
	}
	role := mcpActiveRole(c)
	scopes := service.MCPScopesForRole(role)
	if scopes == nil {
		scopes = []service.MCPScopeInfo{}
	}
	return liveGameOK(c, fiber.Map{
		"role": role, "allowed": service.MCPRoleAllowed(role), "scopes": scopes,
		"expiry_days": service.MCPTokenExpiryDays, "default_expiry_days": 90, "max_tokens": service.MCPMaxActiveTokens,
		"mcp_url": h.publicURL(c), "protocol_versions": service.MCPProtocolVersions,
	})
}

// List handles GET /api/me/mcp/tokens.
func (h *MCPTokenHandler) List(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	items, err := h.tokens.List(c.Context(), userID)
	if err != nil {
		return mcpFail(c, err)
	}
	if items == nil {
		items = []model.MCPAccessToken{}
	}
	return liveGameOK(c, items)
}

// Create handles POST /api/me/mcp/tokens {name, scopes, expiry_days}. Vai trò = vai trò đang hoạt động của phiên.
// Bản rõ của token chỉ có trong phản hồi này.
func (h *MCPTokenHandler) Create(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	var body struct {
		Name       string   `json:"name"`
		Scopes     []string `json:"scopes"`
		ExpiryDays int      `json:"expiry_days"`
	}
	if err := c.BodyParser(&body); err != nil {
		return liveGameFail(c, fiber.StatusBadRequest, "ERR_VALIDATION", "Dữ liệu gửi lên không hợp lệ.")
	}
	created, err := h.tokens.Create(c.Context(), userID, mcpActiveRole(c), service.CreateMCPTokenInput{
		Name: body.Name, Scopes: body.Scopes, ExpiryDays: body.ExpiryDays,
	})
	if err != nil {
		return mcpFail(c, err)
	}
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": fiber.Map{
		"token": created.Token, "plaintext": created.Plaintext, "mcp_url": h.publicURL(c),
	}})
}

// Revoke handles DELETE /api/me/mcp/tokens/:id.
func (h *MCPTokenHandler) Revoke(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return mcpFail(c, service.ErrMCPTokenNotFound)
	}
	if err := h.tokens.Revoke(c.Context(), userID, id); err != nil {
		return mcpFail(c, err)
	}
	return liveGameOK(c, fiber.Map{"revoked": true})
}

// RevokeAll handles POST /api/me/mcp/tokens/revoke-all: thu hồi mọi token cá nhân VÀ ngắt mọi ứng dụng OAuth.
func (h *MCPTokenHandler) RevokeAll(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	n, err := h.tokens.RevokeAll(c.Context(), userID)
	if err != nil {
		return mcpFail(c, err)
	}
	apps := 0
	if h.oauth != nil {
		if apps, err = h.oauth.RevokeAllGrants(c.Context(), userID); err != nil {
			return mcpFail(c, err)
		}
	}
	return liveGameOK(c, fiber.Map{"revoked": n, "revoked_apps": apps})
}

// Calls handles GET /api/me/mcp/tokens/:id/calls: 50 lời gọi tool gần nhất của token.
func (h *MCPTokenHandler) Calls(c *fiber.Ctx) error {
	userID, ok := liveGameUser(c)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return mcpFail(c, service.ErrMCPTokenNotFound)
	}
	items, err := h.tokens.RecentCalls(c.Context(), userID, id, 50)
	if err != nil {
		return mcpFail(c, err)
	}
	if items == nil {
		items = []model.MCPToolCallLog{}
	}
	return liveGameOK(c, items)
}
