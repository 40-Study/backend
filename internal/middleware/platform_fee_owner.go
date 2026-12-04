package middleware

// Ai được xem / đóng phí sàn của tổ chức đang chọn (GD0 B0e, 04/12/2026). Trước đây chỉ vai ORG_OWNER; nay theo quyền của
// ORG ROLE trong tổ chức đang chọn (không tính system role: system role ORG_OWNER không gắn với tổ chức nào):
//   - ORG_PLATFORM_FEE_MANAGE: xem mức phí/hoá đơn, tạo hoá đơn, kiểm tra thanh toán (ORG_OWNER, ORG_ADMIN, ORG_ACCOUNTANT
//     mặc định có);
//   - ORG_FINANCE_VIEW: chỉ xem (GET), không tạo / không đóng.
// Vai TEACHER đóng phí của chính mình, không qua kiểm tra này. Chỉ vai làm việc cho tổ chức (không thuộc
// platformFeeExemptOrgRoles) mới được xét.

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// PlatformFeeOrgLocal — Locals chứa id tổ chức (uuid.UUID) mà user đã được kiểm quyền phí sàn. Handler chỉ coi tổ chức
// là chủ phí sàn khi có Locals này (thiếu middleware = không ai đóng được phí tổ chức: thất bại đóng).
const PlatformFeeOrgLocal = "platform_fee_org_id"

const (
	orgPlatformFeeManagePermission = "ORG_PLATFORM_FEE_MANAGE"
	orgFinanceViewPermission       = "ORG_FINANCE_VIEW"
)

// PlatformFeeOrgAccess gắn sau AuthMiddleware trên các route /platform-fee/*. pay=true: route tạo/đóng hoá đơn (cần
// ORG_PLATFORM_FEE_MANAGE); pay=false: route xem (ORG_PLATFORM_FEE_MANAGE hoặc ORG_FINANCE_VIEW). Không đủ quyền thì
// không đặt Locals và để handler trả PLATFORM_FEE_NOT_PARTNER (403) như vai không có phí sàn.
func (pc *PermissionChecker) PlatformFeeOrgAccess(pay bool) fiber.Handler {
	return func(c *fiber.Ctx) error {
		userID, ok := localsUUID(c, "user_id")
		if !ok || userID == uuid.Nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"success": false, "message": "unauthorized"})
		}
		role, orgID := ActorScope(c)
		// TEACHER: phí của chính mình (handler). Vai không làm việc cho tổ chức (học viên, phụ huynh, admin hệ thống, ứng
		// viên giảng viên; cùng tập miễn khoá platformFeeExemptOrgRoles) không xem / đóng phí tổ chức dù giữ org role có quyền.
		role = strings.ToUpper(strings.TrimSpace(role))
		if role == "" || role == "TEACHER" || platformFeeExemptOrgRoles[role] || orgID == nil || *orgID == uuid.Nil {
			return c.Next()
		}
		perms, err := pc.resolveOrgRolePermissions(c.Context(), userID, *orgID)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"success": false, "message": "failed to resolve permissions"})
		}
		allowed := hasAllPermissions(perms, []string{orgPlatformFeeManagePermission})
		if !allowed && !pay {
			allowed = hasAllPermissions(perms, []string{orgFinanceViewPermission})
		}
		if allowed {
			c.Locals(PlatformFeeOrgLocal, *orgID)
		}
		return c.Next()
	}
}
