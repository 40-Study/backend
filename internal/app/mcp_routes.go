package app

import (
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerMCPRoutes: máy chủ MCP cho AI agent của người dùng dùng lại đúng AIPlatformToolService của trợ lý AI (cùng
// kiểm quyền), thêm token có phạm vi (cá nhân hoặc OAuth) và nhật ký gọi tool.
func registerMCPRoutes(fiberApp *fiber.App, res *Resources, tools *service.AIPlatformToolService, actions *service.MCPActionServices) {
	tokens := service.NewMCPAccessTokenService(res.DB)
	oauth := service.NewMCPOAuthService(res.DB, res.Redis, tokens)
	configured := strings.TrimRight(strings.TrimSpace(res.Config.MCPPublicURL), "/")
	// Prod phải có URL công khai cố định: suy từ Host của request thì issuer/metadata OAuth đi theo header do client gửi.
	if configured == "" && isProductionEnv(res.Config.Environment) {
		log.Printf("[MCP] MCP_PUBLIC_URL chưa đặt ở production: tắt máy chủ MCP và OAuth của nó")
		return
	}
	urls := handler.MCPURLs{
		Base: func(c *fiber.Ctx) string {
			if configured != "" {
				return configured
			}
			return strings.TrimRight(c.BaseURL(), "/") // dev: theo host của request
		},
		Frontend: res.Config.FrontendURL,
	}
	router.SetupMCPRoutes(fiberApp, res.Config, res.Redis,
		handler.NewMCPHandler(tokens, service.NewMCPServer(tools, tokens).WithWrites(service.NewMCPWriteService(tools, actions, res.Redis)), urls.ResourceMetadata),
		handler.NewMCPOAuthHandler(oauth, urls),
		handler.NewMCPTokenHandler(tokens, oauth, urls.Resource))
}

func isProductionEnv(env string) bool {
	e := strings.ToLower(strings.TrimSpace(env))
	return e == "prod" || e == "production"
}
