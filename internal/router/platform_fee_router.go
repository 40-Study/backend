package router

import (
	"github.com/gofiber/fiber/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupPlatformFeeRoutes — phí sàn theo kỳ.
//
// Đối tác: /platform-fee/*. Giảng viên vai TEACHER đóng phí của mình; với tổ chức đang chọn, ai có ORG_PLATFORM_FEE_MANAGE
// qua org role (ORG_OWNER, ORG_ADMIN, ORG_ACCOUNTANT mặc định) xem và đóng, ai chỉ có ORG_FINANCE_VIEW chỉ xem
// (middleware.PlatformFeeOrgAccess). Nhóm này nằm trong danh sách cho
// phép của middleware.PlatformFeeLock nên đối tác đang bị khoá vẫn xem và đóng phí được.
// Admin (SYSTEM_SETTINGS_MANAGE, cùng quyền với cấu hình % phí sàn): /admin/platform-fee/*.
// Middleware gắn trên từng route (không group.Use) để không lan sang route khác cùng tiền tố.
func SetupPlatformFeeRoutes(api fiber.Router, cfg *config.Config, h *handler.PlatformFeeHandler, rdb *redis.Client, permChecker *middleware.PermissionChecker, auditRec middleware.AuditRecorder) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	verifyLimit := contestUserRateLimit(rdb, "rl:platform-fee:verify", 20)

	feeView, feePay := permChecker.PlatformFeeOrgAccess(false), permChecker.PlatformFeeOrgAccess(true)

	api.Get("/platform-fee/me", auth, feeView, h.My)
	api.Get("/platform-fee/tiers", auth, feeView, h.MyTiers)
	api.Get("/platform-fee/invoices", auth, feeView, h.MyInvoices)
	api.Post("/platform-fee/invoices", auth, feePay, contestUserRateLimit(rdb, "rl:platform-fee:invoice", 20), h.CreateInvoice)
	api.Get("/platform-fee/invoices/:id", auth, feeView, h.MyInvoice)
	api.Post("/platform-fee/invoices/:id/verify", auth, feePay, verifyLimit, h.VerifyMyInvoice)

	admin := permChecker.RequirePermissions("SYSTEM_SETTINGS_MANAGE")
	api.Get("/admin/platform-fee/tiers", auth, admin, h.AdminListTiers)
	api.Post("/admin/platform-fee/tiers", auth, admin, h.AdminCreateTier)
	api.Put("/admin/platform-fee/tiers/:id", auth, admin, h.AdminUpdateTier)
	api.Delete("/admin/platform-fee/tiers/:id", auth, admin, h.AdminDeleteTier)
	api.Get("/admin/platform-fee/owners", auth, admin, h.AdminSearchOwners)
	api.Get("/admin/platform-fee/subscriptions", auth, admin, h.AdminListSubscriptions)
	api.Post("/admin/platform-fee/subscriptions", auth, admin,
		middleware.Audit(auditRec, model.AuditActionPlatformFeeAssign, "platform_subscription", ""), h.AdminAssign)
	api.Delete("/admin/platform-fee/subscriptions/:id", auth, admin,
		middleware.Audit(auditRec, model.AuditActionPlatformFeeUnassign, "platform_subscription", "id"), h.AdminUnassign)
	api.Get("/admin/platform-fee/invoices", auth, admin, h.AdminListInvoices)
	api.Post("/admin/platform-fee/invoices/:id/verify", auth, admin, verifyLimit, h.AdminVerifyInvoice)
	api.Get("/admin/platform-fee/payment-reviews", auth, admin, h.AdminListPaymentReviews)
	api.Post("/admin/platform-fee/payment-reviews/:id/resolve", auth, admin,
		middleware.Audit(auditRec, model.AuditActionPlatformFeeReviewResolve, "platform_fee_payment_review", "id"), h.AdminResolvePaymentReview)
}
