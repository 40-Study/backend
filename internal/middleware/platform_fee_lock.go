package middleware

// Khoá đối tác hết hạn phí sàn (đã chốt 02/12/2026: hết hạn -> khoá toàn bộ quyền, trừ chức năng đóng phí sàn).
//
// Gắn MỘT lần ở cấp app (trước mọi route), nên mọi API hiện có và sau này đều bị chặn mà không phải sửa từng router.
// Chỉ đọc access token để biết vai đang chọn; không thay AuthMiddleware: token sai/hết hạn được cho qua để route tự
// trả 401 như cũ. Ai bị chặn:
//   - vai TEACHER: đăng ký phí sàn của chính user (vai học viên của cùng tài khoản vẫn học được);
//   - vai làm việc cho tổ chức đang chọn (active_org_id), trừ học viên/phụ huynh/admin: đăng ký phí sàn của tổ chức đó. Chủ trung tâm
//     và nhân sự của trung tâm làm việc cho trung tâm, nên trung tâm hết hạn thì họ cùng bị khoá trong ngữ cảnh đó.
// Không bị chặn: nhóm API phí sàn, đăng nhập/hồ sơ (/api/auth/*, đổi vai, đổi tổ chức), thông báo và WebSocket (để nhận
// tin "đã nhận phí" và nhắc hạn), danh sách tổ chức/vai của mình (để đổi ngữ cảnh), health check.

import (
	"context"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/config"
	"study.com/v1/internal/utils"
)

// PlatformFeeLockChecker — nguồn trả lời khoá (service.PlatformFeeLock).
type PlatformFeeLockChecker interface {
	OwnerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time)
}

// PlatformFeeLockedCode — mã lỗi web dựa vào để chuyển về trang đóng phí.
const PlatformFeeLockedCode = "PLATFORM_FEE_EXPIRED"

// platformFeeAllowedPrefixes — đường dẫn đối tác bị khoá vẫn dùng được.
var platformFeeAllowedPrefixes = []string{
	"/api/platform-fee",
	"/api/admin/platform-fee", // admin không tự khoá mình khỏi chỗ gỡ khoá
	"/api/auth/",
	"/api/me/organizations",
	"/api/me/org-roles",
	"/api/me/system-roles",
	"/api/notifications",
	"/api/ws",
	"/api/health",
}

// platformFeeExemptOrgRoles — vai không làm việc cho tổ chức dù đang chọn một tổ chức (học viên, phụ huynh, admin
// hệ thống, ứng viên giảng viên). Học viên bị chặn theo nội dung (PartnerGate), không ở tầng API.
var platformFeeExemptOrgRoles = map[string]bool{"ORG_STUDENT": true, "STUDENT": true, "PARENT": true, "SYSTEM_ADMIN": true, "TEACHER_APPLICANT": true}

// PlatformFeeAllowedPath: đường dẫn nằm trong danh sách cho phép khi bị khoá.
func PlatformFeeAllowedPath(path string) bool {
	if !strings.HasPrefix(path, "/api/") {
		return true
	}
	// Khớp theo từng đoạn đường dẫn: "/api/platform-fee" cho "/api/platform-fee/..." nhưng không cho "/api/platform-feeX".
	for _, p := range platformFeeAllowedPrefixes {
		p = strings.TrimSuffix(p, "/")
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// PlatformFeeLockOwner — một chủ đăng ký phí sàn.
type PlatformFeeLockOwner struct {
	Type string
	ID   uuid.UUID
}

// PlatformFeeLockOwners: các chủ đăng ký mà vai đang chọn làm việc cho. Vai TEACHER -> chính giảng viên; vai làm việc
// cho tổ chức đang chọn -> tổ chức đó. Chỉ VAI ĐỐI TÁC bị khoá ở tầng này (đã chốt 03/12: giảng viên hết hạn vẫn học
// được ở tài khoản học viên). Đổi vai / rời tổ chức để né khoá không có tác dụng vì quyền quản lý lớp và sửa khoá học
// còn bị chặn ở service theo chính lớp / khoá đó (service/platform_fee_gate.go).
func PlatformFeeLockOwners(claims *utils.Claims) []PlatformFeeLockOwner {
	role := strings.ToUpper(strings.TrimSpace(claims.ActiveRole))
	var out []PlatformFeeLockOwner
	if role == "TEACHER" {
		out = append(out, PlatformFeeLockOwner{Type: "TEACHER", ID: claims.UserID})
	}
	if claims.ActiveOrgID != nil && *claims.ActiveOrgID != uuid.Nil && !platformFeeExemptOrgRoles[role] {
		out = append(out, PlatformFeeLockOwner{Type: "ORG", ID: *claims.ActiveOrgID})
	}
	return out
}

// PlatformFeeLock chặn (403 PLATFORM_FEE_EXPIRED) mọi API của đối tác đang hết hạn phí sàn, trừ danh sách cho phép.
func PlatformFeeLock(cfg *config.Config, checker PlatformFeeLockChecker) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Router không phân biệt hoa thường ("/API/Courses" vẫn tới route), nên so allow-list trên đường dẫn chữ thường.
		if checker == nil || c.Method() == fiber.MethodOptions || PlatformFeeAllowedPath(strings.ToLower(c.Path())) {
			return c.Next()
		}
		token := c.Cookies("accessToken")
		if token == "" {
			if h := c.Get("Authorization"); len(h) > 7 && h[:7] == "Bearer " {
				token = h[7:]
			}
		}
		if token == "" {
			return c.Next()
		}
		claims, err := utils.ParseToken(cfg, token)
		if err != nil || claims.TokenType != utils.TokenTypeAccess {
			return c.Next()
		}
		for _, owner := range PlatformFeeLockOwners(claims) {
			locked, paidUntil := checker.OwnerLocked(c.Context(), owner.Type, owner.ID)
			if !locked {
				continue
			}
			body := fiber.Map{
				"code":       PlatformFeeLockedCode,
				"message":    "Phí sàn đã hết hạn nên tài khoản tạm khoá. Vui lòng thanh toán phí sàn để tiếp tục.",
				"owner_type": owner.Type,
			}
			if paidUntil != nil {
				body["paid_until"] = paidUntil.UTC().Format(time.RFC3339)
			}
			return c.Status(fiber.StatusForbidden).JSON(body)
		}
		return c.Next()
	}
}
