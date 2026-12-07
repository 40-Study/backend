package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// SetupMCPRoutes: máy chủ MCP cho AI agent của người dùng + OAuth 2.1 của nó + trang quản lý "Kết nối AI".
//
//   - /api/mcp: xác thực bằng token Bearer (không cookie), giới hạn theo IP trước khi xác thực và theo token sau đó.
//   - /.well-known/*, /api/oauth/{register,token,revoke}: công khai theo chuẩn OAuth, giới hạn theo IP.
//   - /api/oauth/authorize/*, /api/me/mcp/*: cần đăng nhập web (JWT), thao tác trên dữ liệu của chính người dùng.
func SetupMCPRoutes(app *fiber.App, cfg *config.Config, rdb *redis.Client, mcp *handler.MCPHandler, oauth *handler.MCPOAuthHandler, tokens *handler.MCPTokenHandler) {
	trusted := middleware.NewTrustedProxySet(cfg.ResolvedTrustedProxies())
	auth := middleware.AuthMiddleware(cfg, rdb)
	perIP := func(prefix string, max int, window time.Duration) fiber.Handler {
		return middleware.RateLimiter(rdb, middleware.RateLimitConfig{Max: max, Window: window, KeyPrefix: prefix, TrustedProxies: trusted})
	}
	perUser := func(prefix string, max int, window time.Duration) fiber.Handler {
		return middleware.RateLimiter(rdb, middleware.RateLimitConfig{Max: max, Window: window, KeyPrefix: prefix,
			KeyGenerator: func(c *fiber.Ctx) string {
				if id, ok := c.Locals("user_id").(interface{ String() string }); ok {
					return id.String()
				}
				return "anonymous"
			}})
	}

	app.Get("/.well-known/oauth-protected-resource", oauth.ProtectedResource)
	app.Get("/.well-known/oauth-protected-resource/api/mcp", oauth.ProtectedResource)
	app.Get("/.well-known/oauth-authorization-server", oauth.AuthorizationServer)

	keep := middleware.KeepErrorBody
	app.Post("/api/oauth/register", keep, perIP("mcp_oauth_register", 20, time.Hour), middleware.MaxBodyBytes(16<<10), oauth.Register)
	app.Post("/api/oauth/token", keep, perIP("mcp_oauth_token", 60, time.Minute), middleware.MaxBodyBytes(16<<10), oauth.Token)
	app.Post("/api/oauth/revoke", keep, perIP("mcp_oauth_revoke", 60, time.Minute), middleware.MaxBodyBytes(16<<10), oauth.Revoke)
	app.Get("/api/oauth/authorize/info", auth, oauth.AuthorizeInfo)
	// Cookie đăng nhập là SameSite=None ở prod: chặn POST chéo site (CSRF) bằng kiểm Origin trước khi xác thực.
	app.Post("/api/oauth/authorize/decision", middleware.SameOriginRequired(cfg.ResolvedAllowedOrigins()), auth, perUser("mcp_oauth_decision", 30, time.Hour), oauth.Decision)

	mcpTokenLimit := middleware.RateLimiter(rdb, middleware.RateLimitConfig{Max: 120, Window: time.Minute, KeyPrefix: "mcp_token", KeyGenerator: handler.MCPRateLimitKey})
	app.Post("/api/mcp", keep, perIP("mcp_ip", 300, time.Minute), middleware.MaxBodyBytes(256<<10), mcp.Authenticate, mcpTokenLimit, mcp.Post)
	app.Get("/api/mcp", mcp.MethodNotAllowed)
	app.Delete("/api/mcp", mcp.MethodNotAllowed)

	me := app.Group("/api/me/mcp", auth)
	me.Get("/config", tokens.Config)
	me.Get("/tokens", tokens.List)
	me.Post("/tokens", perUser("mcp_token_create", 20, time.Hour), middleware.MaxBodyBytes(16<<10), tokens.Create)
	me.Post("/tokens/revoke-all", tokens.RevokeAll)
	me.Delete("/tokens/:id", tokens.Revoke)
	me.Get("/tokens/:id/calls", tokens.Calls)
	me.Get("/apps", oauth.ListApps)
	me.Delete("/apps/:id", oauth.RevokeApp)
	me.Get("/apps/:id/calls", tokens.Calls)
}
