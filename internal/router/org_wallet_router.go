package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

// orgWalletReadPerms: xem ví doanh thu của tổ chức (ORG-3.1). Vai kế toán, quản trị và chủ tổ chức có ORG_FINANCE_VIEW.
var orgWalletReadPerms = []string{"ORG_FINANCE_VIEW"}

// SetupOrgWalletRoutes: GET /organizations/:organization_id/wallet và /wallet/transactions. RequireOrgAnyPermission đòi org role
// trong ĐÚNG tổ chức trên URL và tổ chức đó là active_org_id (quản trị hệ thống qua theo vai đang chọn). Chỉ đọc: chưa có
// rút tiền hay chia doanh thu.
func SetupOrgWalletRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgWalletHandler, rdb *redis.Client, pc *middleware.PermissionChecker) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	read := pc.RequireOrgAnyPermission("organization_id", orgWalletReadPerms...)

	wallet := api.Group("/organizations/:organization_id/wallet", auth, read)
	wallet.Get("/", h.GetWallet)
	wallet.Get("/transactions", h.ListTransactions)
}
