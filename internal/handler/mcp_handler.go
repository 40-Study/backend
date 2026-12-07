package handler

import (
	"errors"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/service"
)

// MCPHandler: endpoint MCP (Streamable HTTP, không giữ phiên) tại /api/mcp. Xác thực bằng token Bearer của người dùng
// (token cá nhân hoặc token OAuth, cùng một bảng), không dùng cookie đăng nhập web.
type MCPHandler struct {
	tokens *service.MCPAccessTokenService
	server *service.MCPServer
	// resourceMetadataURL: URL tài liệu Protected Resource Metadata (RFC 9728) để client tự mở luồng đăng nhập OAuth
	// khi nhận 401; "" = OAuth chưa bật, chỉ trả "Bearer".
	resourceMetadataURL func(c *fiber.Ctx) string
}

func NewMCPHandler(tokens *service.MCPAccessTokenService, server *service.MCPServer, resourceMetadataURL func(c *fiber.Ctx) string) *MCPHandler {
	return &MCPHandler{tokens: tokens, server: server, resourceMetadataURL: resourceMetadataURL}
}

const mcpPrincipalKey = "mcp_principal"

func (h *MCPHandler) unauthorized(c *fiber.Ctx) error {
	challenge := `Bearer realm="fortex-mcp"`
	if h.resourceMetadataURL != nil {
		if u := h.resourceMetadataURL(c); u != "" {
			challenge += `, resource_metadata="` + u + `"`
		}
	}
	c.Set(fiber.HeaderWWWAuthenticate, challenge)
	return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
		"jsonrpc": "2.0", "id": nil,
		"error": fiber.Map{"code": -32001, "message": "Unauthorized: token MCP thiếu, sai, hết hạn hoặc đã bị thu hồi."},
	})
}

// Authenticate là middleware: đọc "Authorization: Bearer <token>", xác thực, đặt principal vào Locals.
func (h *MCPHandler) Authenticate(c *fiber.Ctx) error {
	auth := c.Get(fiber.HeaderAuthorization)
	if len(auth) < 8 || !strings.EqualFold(auth[:7], "Bearer ") {
		return h.unauthorized(c)
	}
	p, err := h.tokens.Authenticate(c.Context(), auth[7:])
	if errors.Is(err, service.ErrMCPUnauthorized) {
		return h.unauthorized(c)
	}
	if err != nil {
		log.Printf("[MCP] xác thực token lỗi: %v", err)
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"jsonrpc": "2.0", "id": nil, "error": fiber.Map{"code": -32603, "message": "Service temporarily unavailable"},
		})
	}
	c.Locals(mcpPrincipalKey, p)
	return c.Next()
}

// MCPRateLimitKey: khoá giới hạn tần suất theo token (dùng sau Authenticate).
func MCPRateLimitKey(c *fiber.Ctx) string {
	if p, ok := c.Locals(mcpPrincipalKey).(*service.MCPPrincipal); ok {
		return p.TokenID.String()
	}
	return "anonymous"
}

// Post handles POST /api/mcp: một thông điệp JSON-RPC.
func (h *MCPHandler) Post(c *fiber.Ctx) error {
	p, ok := c.Locals(mcpPrincipalKey).(*service.MCPPrincipal)
	if !ok {
		return h.unauthorized(c)
	}
	// Sau initialize, client gửi MCP-Protocol-Version ở mọi request; bản không hỗ trợ -> 400 theo đặc tả.
	if v := c.Get("MCP-Protocol-Version"); v != "" && !service.MCPVersionSupported(v) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"jsonrpc": "2.0", "id": nil, "error": fiber.Map{"code": -32600, "message": "Unsupported MCP-Protocol-Version"},
		})
	}
	if ct := c.Get(fiber.HeaderContentType); ct != "" && !strings.HasPrefix(strings.ToLower(ct), fiber.MIMEApplicationJSON) {
		return c.Status(fiber.StatusUnsupportedMediaType).JSON(fiber.Map{
			"jsonrpc": "2.0", "id": nil, "error": fiber.Map{"code": -32600, "message": "Content-Type must be application/json"},
		})
	}
	reply := h.server.Handle(c.Context(), p, c.Body())
	c.Set(fiber.HeaderCacheControl, "no-store")
	if reply.Body == nil {
		return c.SendStatus(fiber.StatusAccepted)
	}
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSONCharsetUTF8)
	return c.Send(reply.Body)
}

// MethodNotAllowed handles GET/DELETE /api/mcp: máy chủ không mở luồng SSE và không giữ phiên.
func (h *MCPHandler) MethodNotAllowed(c *fiber.Ctx) error {
	c.Set(fiber.HeaderAllow, fiber.MethodPost)
	return c.SendStatus(fiber.StatusMethodNotAllowed)
}
