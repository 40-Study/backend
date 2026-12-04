package router

import (
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
)

// SetupOrgOwnershipRoutes: chuyển quyền sở hữu tổ chức (GD0 B0d). Chỉ cần đăng nhập ở route: service kiểm người gọi là chủ
// tổ chức theo TÊN vai ORG_OWNER (ORG_ADMIN có đủ quyền tổ chức nhưng bị 403 ORG_OWNER_ONLY), hoặc là người nhận của yêu
// cầu đang chờ. Vì không qua RequireOrgPermission nên dùng Audit (không phải AuditOrg); handler gắn tổ chức bằng
// SetAuditOrganization sau khi service đã xác nhận người gọi.
func SetupOrgOwnershipRoutes(api fiber.Router, cfg *config.Config, h *handler.OrgOwnershipTransferHandler, rdb *redis.Client, auditRec middleware.AuditRecorder) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	org := api.Group("/organizations")
	org.Get("/:id/ownership-transfer", auth, h.Get)
	org.Post("/:id/ownership-transfer", auth, orgOwnerTransferRequestLimiter(rdb), middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferRequest, "organization", "id"), h.Request)
	org.Delete("/:id/ownership-transfer", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferCancel, "organization", "id"), h.Cancel)
	org.Post("/:id/ownership-transfer/accept", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferAccept, "organization", "id"), h.Accept)
}

// Review M3: tạo yêu cầu chuyển quyền (gửi OTP + email, kiểm mật khẩu) tối đa 3 lần / 15 phút cho mỗi (người gọi, tổ chức).
// Mọi lượt đều tính (kể cả sai mật khẩu) để không đoán mật khẩu hay spam email người nhận.
const (
	orgOwnerTransferRequestMax    = 3
	orgOwnerTransferRequestWindow = 15 * time.Minute
)

func orgOwnerTransferRequestLimiter(rdb *redis.Client) fiber.Handler {
	return middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: orgOwnerTransferRequestMax, Window: orgOwnerTransferRequestWindow, KeyPrefix: "rl:org-owner-transfer",
		KeyGenerator: func(c *fiber.Ctx) string {
			id, _ := c.Locals("user_id").(uuid.UUID)
			return id.String() + ":" + c.Params("id")
		},
		OnLimited: func(c *fiber.Ctx, retryAfter int) error {
			return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
				"code":        "ERR_RATE_LIMITED",
				"message":     "Bạn đã tạo yêu cầu chuyển quyền sở hữu quá " + strconv.Itoa(orgOwnerTransferRequestMax) + " lần trong 15 phút. Vui lòng thử lại sau.",
				"retry_after": retryAfter,
			})
		},
	})
}
