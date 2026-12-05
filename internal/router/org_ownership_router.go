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
	org.Post("/:id/ownership-transfer", auth, canonicalOrgIDParam, orgOwnerTransferUserLimiter(rdb), orgOwnerTransferRequestLimiter(rdb), middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferRequest, "organization", "id"), h.Request)
	org.Delete("/:id/ownership-transfer", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferCancel, "organization", "id"), h.Cancel)
	org.Post("/:id/ownership-transfer/accept", auth, middleware.Audit(auditRec, model.AuditActionOrganizationOwnershipTransferAccept, "organization", "id"), h.Accept)
}

// Review M3: tạo yêu cầu chuyển quyền (gửi OTP + email, kiểm mật khẩu/OTP người chuyển) bị giới hạn ở HAI tầng, mọi lượt
// đều tính (kể cả sai mật khẩu, sai OTP người chuyển, lượt chỉ để nhận OTP người chuyển):
//   - mỗi (người gọi, tổ chức): 3 lần / 15 phút;
//   - mỗi người gọi, cộng dồn mọi tổ chức: 5 lần / 15 phút — chủ nhiều tổ chức không nhân được số lần đoán mật khẩu hay
//     số email gửi đi theo số tổ chức.
const (
	orgOwnerTransferRequestMax     = 3
	orgOwnerTransferUserRequestMax = 5
	orgOwnerTransferRequestWindow  = 15 * time.Minute
	orgOwnerTransferOrgLocal       = "org_owner_transfer_org_id"
)

// canonicalOrgIDParam (review verify, Medium): uuid.Parse nhận nhiều cách viết cho cùng một id (hoa/thường, {...},
// urn:uuid:, không gạch nối). Khoá giới hạn dựng từ chuỗi thô trên URL thì mỗi cách viết là một bộ đếm riêng -> vượt giới
// hạn. Ở đây parse một lần, từ chối id sai (400, trước mọi bộ đếm) và lưu dạng chuẩn cho limiter.
func canonicalOrgIDParam(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil || id == uuid.Nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "organization_id không hợp lệ", "code": "INVALID_ORGANIZATION_ID",
		})
	}
	c.Locals(orgOwnerTransferOrgLocal, id.String())
	return c.Next()
}

func orgOwnerTransferLimited(max int, scope string) func(c *fiber.Ctx, retryAfter int) error {
	return func(c *fiber.Ctx, retryAfter int) error {
		return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
			"code":        "ERR_RATE_LIMITED",
			"message":     "Bạn đã tạo yêu cầu chuyển quyền sở hữu quá " + strconv.Itoa(max) + " lần trong 15 phút" + scope + ". Vui lòng thử lại sau.",
			"retry_after": retryAfter,
		})
	}
}

func transferCaller(c *fiber.Ctx) string {
	id, _ := c.Locals("user_id").(uuid.UUID)
	return id.String()
}

func orgOwnerTransferUserLimiter(rdb *redis.Client) fiber.Handler {
	return middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: orgOwnerTransferUserRequestMax, Window: orgOwnerTransferRequestWindow, KeyPrefix: "rl:org-owner-transfer-user",
		KeyGenerator: transferCaller,
		OnLimited:    orgOwnerTransferLimited(orgOwnerTransferUserRequestMax, " (tính cả các tổ chức)"),
	})
}

func orgOwnerTransferRequestLimiter(rdb *redis.Client) fiber.Handler {
	return middleware.RateLimiter(rdb, middleware.RateLimitConfig{
		Max: orgOwnerTransferRequestMax, Window: orgOwnerTransferRequestWindow, KeyPrefix: "rl:org-owner-transfer",
		KeyGenerator: func(c *fiber.Ctx) string {
			org, _ := c.Locals(orgOwnerTransferOrgLocal).(string)
			return transferCaller(c) + ":" + org
		},
		OnLimited: orgOwnerTransferLimited(orgOwnerTransferRequestMax, " cho tổ chức này"),
	})
}
