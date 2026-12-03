package middleware

import (
	"context"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/data"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// PermissionChecker tính tập permission thực tế của user (từ system role + org role
// theo active_org_id hiện tại) và cung cấp middleware để gate route theo permission.
//
// Đây là phần triển khai thật cho RequirePermissions — trước đây hàm này là no-op
// (không kiểm tra gì, cũng không gọi c.Next()) nên không route nào dùng được.
type PermissionChecker struct {
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface
	systemRoleRepo     repository.SystemRoleRepositoryInterface
	userOrgRoleRepo    repository.UserOrganizationRoleRepositoryInterface
	roleRepo           repository.RoleRepositoryInterface
}

// NewPermissionChecker khởi tạo PermissionChecker từ các repository đã có sẵn trong app.
func NewPermissionChecker(
	userSystemRoleRepo repository.UserSystemRoleRepositoryInterface,
	systemRoleRepo repository.SystemRoleRepositoryInterface,
	userOrgRoleRepo repository.UserOrganizationRoleRepositoryInterface,
	roleRepo repository.RoleRepositoryInterface,
) *PermissionChecker {
	return &PermissionChecker{
		userSystemRoleRepo: userSystemRoleRepo,
		systemRoleRepo:     systemRoleRepo,
		userOrgRoleRepo:    userOrgRoleRepo,
		roleRepo:           roleRepo,
	}
}

// hasWildcard trả về true nếu tập permission có quyền "*" (SYSTEM_ADMIN) — vượt qua mọi permission.
func hasWildcard(granted []string) bool {
	for _, p := range granted {
		if p == "*" {
			return true
		}
	}
	return false
}

// hasAllPermissions là hàm thuần (không side-effect, không DB) để unit test riêng —
// tách khỏi phần resolve permission từ DB theo yêu cầu "tách logic thuần ra hàm riêng".
func hasAllPermissions(granted []string, required []string) bool {
	if hasWildcard(granted) {
		return true
	}
	grantedSet := make(map[string]struct{}, len(granted))
	for _, p := range granted {
		grantedSet[p] = struct{}{}
	}
	for _, req := range required {
		if _, ok := grantedSet[req]; !ok {
			return false
		}
	}
	return true
}

// resolvePermissions gộp permission từ:
//  1. CHỈ system role khớp active_role trong token (user phải đang giữ role đó ở trạng thái ACTIVE).
//  2. Org role user đang giữ trong activeOrgID hiện tại (nếu JWT có active_org_id).
//
// Vì sao không gộp MỌI system role như trước: tài khoản vừa là TEACHER vừa là STUDENT đang chọn vai
// STUDENT (active_role=STUDENT) vẫn qua được cổng COURSES_CREATE/CONTESTS_MANAGE_OWN... — vai đang chọn
// mất ý nghĩa, phiên học viên mang quyền giáo viên (vi phạm tách vai / least privilege). Muốn dùng quyền
// giáo viên thì phải switch-role để token mang active_role=TEACHER.
//
// active_role rỗng (token cũ/lỗi) hoặc là tên org role (role_type=organization) thì KHÔNG có quyền system
// role nào — thất bại đóng, không quay lại gộp tất cả. Org role vẫn tính theo active_org_id như cũ.
//
// Role có permission "*" (SYSTEM_ADMIN) sẽ vượt qua mọi permission yêu cầu — xử lý ở hasAllPermissions.
func (pc *PermissionChecker) resolvePermissions(ctx context.Context, userID uuid.UUID, activeRole string, activeOrgID *uuid.UUID) ([]string, error) {
	perms, err := pc.resolveActiveSystemRolePermissions(ctx, userID, activeRole)
	if err != nil {
		return nil, err
	}

	if activeOrgID != nil {
		orgPerms, err := pc.resolveOrgRolePermissions(ctx, userID, *activeOrgID)
		if err != nil {
			return nil, err
		}
		perms = append(perms, orgPerms...)
	}

	return perms, nil
}

// resolveActiveSystemRolePermissions: permission của ĐÚNG system role tên activeRole, chỉ khi user đang giữ
// role đó (user_system_roles ACTIVE). Tên vai lấy từ claim đã ký nên không giả được, nhưng vẫn phải đối chiếu
// với DB: vai có thể đã bị thu hồi sau khi token được cấp.
func (pc *PermissionChecker) resolveActiveSystemRolePermissions(ctx context.Context, userID uuid.UUID, activeRole string) ([]string, error) {
	if activeRole == "" {
		return nil, nil
	}
	role, err := pc.systemRoleRepo.GetSystemRoleByName(ctx, activeRole)
	if err != nil {
		return nil, err
	}
	if role == nil {
		// active_role là org role (hoặc vai đã bị xoá): không có quyền system role nào.
		return nil, nil
	}
	systemRoles, err := pc.userSystemRoleRepo.FindByUserID(ctx, userID, model.UserSystemRoleStatusActive)
	if err != nil {
		return nil, err
	}
	for _, usr := range systemRoles {
		if usr.SystemRoleID != role.ID {
			continue
		}
		rolePerms, err := pc.systemRoleRepo.GetPermissionsBySystemRoleID(ctx, usr.SystemRoleID)
		if err != nil {
			return nil, err
		}
		perms := make([]string, 0, len(rolePerms))
		for _, p := range rolePerms {
			perms = append(perms, p.Name)
		}
		return perms, nil
	}
	return nil, nil
}

// resolveOrgRolePermissions: quyền user có TRONG MỘT tổ chức, chỉ từ org role đang active. Tách khỏi
// resolvePermissions để HasOrgRolePermission (không cần JWT active_org_id) dùng đúng bộ lọc S6 này,
// không chép lại.
func (pc *PermissionChecker) resolveOrgRolePermissions(ctx context.Context, userID, orgID uuid.UUID) ([]string, error) {
	var perms []string
	orgRoles, err := pc.userOrgRoleRepo.FindByUserAndOrganization(ctx, userID, orgID, model.UserOrgRoleStatusActive)
	if err != nil {
		return nil, err
	}
	for _, uor := range orgRoles {
		// Role bị vô hiệu hoá (status khác active) hoặc đã xoá mềm thì không cấp quyền, dù user_organization_roles
		// của người đó vẫn active. Role xoá mềm được GetRoleByID bỏ qua (nil); role inactive phải loại tường minh.
		role, err := pc.roleRepo.GetRoleByID(ctx, uor.RoleID)
		if err != nil {
			return nil, err
		}
		if role == nil || role.Status != model.RoleStatusActive {
			continue
		}
		rolePerms, err := pc.roleRepo.GetPermissionsByRoleID(ctx, uor.RoleID)
		if err != nil {
			return nil, err
		}
		for _, p := range rolePerms {
			// S6: org role chỉ được mang quyền THUỘC PHẠM VI TỔ CHỨC (SSOT
			// data/permissions/org_owner_permissions.json). Quyền hệ thống nằm trong một org
			// role (do gán cũ chưa bị chặn, hoặc ghi thẳng DB) KHÔNG được cộng vào tập quyền,
			// nếu không ORG_OWNER tự nâng mình thành admin nền tảng: RequirePermissions(
			// "SYSTEM_SETTINGS_MANAGE"/"PAYMENTS_MANAGE"...) và isAdminActor đều đọc tập này.
			if !data.IsOrgPermission(p.Name) {
				continue
			}
			perms = append(perms, p.Name)
		}
	}
	return perms, nil
}

// HasOrgRolePermission: user có `permission` qua ORG ROLE đang active trong đúng tổ chức orgID. Cố ý
// KHÔNG tính system role: vai hệ thống tên ORG_OWNER mang cùng 7 quyền org nhưng không gắn với tổ chức
// nào, nên dùng HasPermission ở đây sẽ biến nó thành chủ của MỌI tổ chức.
func (pc *PermissionChecker) HasOrgRolePermission(ctx context.Context, userID, orgID uuid.UUID, permission string) (bool, error) {
	granted, err := pc.resolveOrgRolePermissions(ctx, userID, orgID)
	if err != nil {
		return false, err
	}
	return hasAllPermissions(granted, []string{permission}), nil
}

// IsSystemAdmin: user có quyền quản trị hệ thống (SYSTEM_SETTINGS_MANAGE, cùng permission isAdminActor ở
// handler) qua system role. Org role không thể cộng quyền này (bộ lọc S6) nên bỏ qua active_org_id không
// đổi kết quả.
//
// Lưu ý: hàm này KHÔNG theo active_role (gộp mọi system role) vì caller ở tầng service (chấm điểm lớp, giám sát
// bảng trắng) không có token trong tay. Chỉ dùng cho quyết định "người này có phải admin nền tảng không"; cổng
// theo request phải dùng HasPermission/RequirePermissions với active_role.
func (pc *PermissionChecker) IsSystemAdmin(ctx context.Context, userID uuid.UUID) (bool, error) {
	granted, err := pc.resolveSystemOnlyPermissions(ctx, userID)
	if err != nil {
		return false, err
	}
	return hasAllPermissions(granted, []string{"SYSTEM_SETTINGS_MANAGE"}), nil
}

// resolveSystemOnlyPermissions gộp permission của MỌI system role ACTIVE (không theo active_role, bỏ qua org
// role). Chỉ IsSystemAdmin dùng (caller không có token); cổng theo request dùng resolveActiveSystemRolePermissions.
//
// Lưu ý: seeder (seeds/seeder.go) mở rộng permission "*" trong data/roles.json thành TOÀN BỘ
// permission cụ thể trong catalog rồi gán từng cái vào system_role_permissions — KHÔNG lưu một
// permission tên literal "*" trong DB. Vì vậy SYSTEM_ADMIN nắm mọi permission (kể cả permission
// vốn thuộc org role như ORG_ROLES_MANAGE/ORG_MEMBERS_MANAGE) qua system role, không cần
// wildcard string để nhận diện — hasWildcard() ở trên chỉ là fallback nếu tương lai có permission
// tên đúng "*" được seed/tạo tay.
func (pc *PermissionChecker) resolveSystemOnlyPermissions(ctx context.Context, userID uuid.UUID) ([]string, error) {
	var perms []string
	systemRoles, err := pc.userSystemRoleRepo.FindByUserID(ctx, userID, model.UserSystemRoleStatusActive)
	if err != nil {
		return nil, err
	}
	for _, usr := range systemRoles {
		rolePerms, err := pc.systemRoleRepo.GetPermissionsBySystemRoleID(ctx, usr.SystemRoleID)
		if err != nil {
			return nil, err
		}
		for _, p := range rolePerms {
			perms = append(perms, p.Name)
		}
	}
	return perms, nil
}

// HasPermission cho phép service/handler kiểm tra ad-hoc (không qua middleware fiber) —
// ví dụ để quyết định "override quyền owner" khi user có wildcard. activeRole/activeOrgID lấy từ token
// (xem ActorScope); activeRole rỗng = không có quyền system role nào.
func (pc *PermissionChecker) HasPermission(ctx context.Context, userID uuid.UUID, activeRole string, activeOrgID *uuid.UUID, permission string) (bool, error) {
	granted, err := pc.resolvePermissions(ctx, userID, activeRole, activeOrgID)
	if err != nil {
		return false, err
	}
	return hasAllPermissions(granted, []string{permission}), nil
}

func localsUUID(c *fiber.Ctx, key string) (uuid.UUID, bool) {
	v, ok := c.Locals(key).(uuid.UUID)
	return v, ok
}

// ActorScope đọc phạm vi quyền của người gọi từ Locals do AuthMiddleware gắn: active_role (vai đang chọn) và
// active_org_id (tổ chức đang chọn, nil = độc lập). Mọi chỗ gọi HasPermission theo request dùng hàm này để không
// ai quên truyền active_role.
func ActorScope(c *fiber.Ctx) (string, *uuid.UUID) {
	role, _ := c.Locals("active_role").(string)
	var activeOrgID *uuid.UUID
	if orgID, ok := localsUUID(c, "active_org_id"); ok {
		activeOrgID = &orgID
	}
	return role, activeOrgID
}

// RequirePermissions chỉ cho qua khi user (từ Locals "user_id", do AuthMiddleware set) có
// ĐỦ toàn bộ các permission yêu cầu — thiếu bất kỳ permission nào trả 403.
// Route phải đứng SAU AuthMiddleware (không có "user_id" trong Locals -> 401).
func (pc *PermissionChecker) RequirePermissions(permissions ...string) fiber.Handler {
	return pc.gate(func(granted []string) (string, bool) {
		for _, p := range permissions {
			if !hasAllPermissions(granted, []string{p}) {
				return "forbidden: missing permission " + p, false
			}
		}
		return "", true
	})
}

// RequireAnyPermission cho qua khi user có ÍT NHẤT MỘT trong các permission (RequirePermissions đòi đủ cả).
// Dùng cho endpoint đọc dùng chung bởi nhiều màn quản trị mỗi màn do một quyền riêng gác (vd danh mục vai trò hệ
// thống: trang vai trò, trang người dùng, trang thông báo). SYSTEM_ADMIN ("*") luôn qua. Không có permission nào
// được truyền thì KHÔNG ai qua (thất bại đóng), không phải mọi người qua.
func (pc *PermissionChecker) RequireAnyPermission(permissions ...string) fiber.Handler {
	return pc.gate(func(granted []string) (string, bool) {
		for _, p := range permissions {
			if hasAllPermissions(granted, []string{p}) {
				return "", true
			}
		}
		return "forbidden: requires one of permissions " + strings.Join(permissions, ", "), false
	})
}

// gate: phần chung của RequirePermissions/RequireAnyPermission — xác thực user_id, gộp permission (system role +
// org role của tổ chức đang chọn) rồi để satisfied quyết định; satisfied trả (thông báo 403, có qua không).
func (pc *PermissionChecker) gate(satisfied func(granted []string) (string, bool)) fiber.Handler {
	return func(c *fiber.Ctx) error {
		userID, ok := localsUUID(c, "user_id")
		if !ok || userID == uuid.Nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"success": false,
				"message": "unauthorized",
			})
		}

		activeRole, activeOrgID := ActorScope(c)

		granted, err := pc.resolvePermissions(c.Context(), userID, activeRole, activeOrgID)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"success": false,
				"message": "failed to resolve permissions",
			})
		}

		if msg, pass := satisfied(granted); !pass {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"success": false,
				"message": msg,
			})
		}

		return c.Next()
	}
}

// RequireOrgPermission gate các route sửa/xóa tài nguyên thuộc một tổ chức cụ thể (param
// trên URL, ví dụ ":id" hoặc ":organization_id"). Cho qua khi:
//  1. User có permission wildcard "*" (SYSTEM_ADMIN), HOẶC
//  2. User có `orgPermission` VÀ active_org_id trong JWT khớp với org trên URL — tức user
//     đang "đứng vai" đúng tổ chức đang thao tác, không phải mượn quyền ORG_OWNER của tổ chức A
//     để sửa tổ chức B.
func (pc *PermissionChecker) RequireOrgPermission(paramName, orgPermission string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		userID, ok := localsUUID(c, "user_id")
		if !ok || userID == uuid.Nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"success": false,
				"message": "unauthorized",
			})
		}

		activeRole, activeOrgID := ActorScope(c)

		granted, err := pc.resolvePermissions(c.Context(), userID, activeRole, activeOrgID)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"success": false,
				"message": "failed to resolve permissions",
			})
		}

		if hasWildcard(granted) {
			return c.Next()
		}

		if !hasAllPermissions(granted, []string{orgPermission}) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"success": false,
				"message": "forbidden: missing permission " + orgPermission,
			})
		}

		// User được cấp orgPermission qua SYSTEM role (vd SYSTEM_ADMIN, vốn nắm mọi permission
		// kể cả permission gốc org qua "*" được seeder mở rộng) -> không cần khớp active_org_id,
		// vì họ không "mượn" quyền của 1 tổ chức cụ thể nào, họ có quyền trên MỌI tổ chức.
		// Chỉ tính system role ĐANG CHỌN (active_role), cùng luật với resolvePermissions.
		systemPerms, err := pc.resolveActiveSystemRolePermissions(c.Context(), userID, activeRole)
		if err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
				"success": false,
				"message": "failed to resolve permissions",
			})
		}
		if hasAllPermissions(systemPerms, []string{orgPermission}) {
			return c.Next()
		}

		// Còn lại: orgPermission chỉ đến từ org role -> bắt buộc active_org_id (JWT) khớp
		// đúng tổ chức trên URL, tránh ORG_OWNER của tổ chức A dùng quyền của mình sửa tổ chức B.
		targetOrgID, err := uuid.Parse(c.Params(paramName))
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"success": false,
				"message": "invalid " + paramName,
			})
		}

		if activeOrgID == nil || *activeOrgID != targetOrgID {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
				"success": false,
				"message": "forbidden: active organization does not match",
			})
		}

		return c.Next()
	}
}

// GrantedPermissions tra tap permission THUC TE ma server dang ap dung cho user (dung resolvePermissions
// nhu RequirePermissions, tuc theo active_role + active_org_id cua token), da khu trung va sap xep de client
// so sanh on dinh.
func (pc *PermissionChecker) GrantedPermissions(ctx context.Context, userID uuid.UUID, activeRole string, activeOrgID *uuid.UUID) ([]string, error) {
	granted, err := pc.resolvePermissions(ctx, userID, activeRole, activeOrgID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(granted))
	out := make([]string, 0, len(granted))
	for _, p := range granted {
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	sort.Strings(out)
	return out, nil
}

// MyPermissions — GET /api/auth/me/permissions, dat SAU AuthMiddleware.
//
// Loi 2 (fullstack-verify-260922): web nap quyen bang GET /system-roles/:id/permissions, route do
// gate ROLES_MANAGE_SYSTEM nen STUDENT/TEACHER luon nhan 403 ngay ca voi role cua chinh ho; bootstrap
// phien bat loi va xoa phien, nguoi dung bi day ve trang chon vai tro ngay sau khi dang nhap. Endpoint
// nay chi tra quyen CUA NGUOI GOI (khong nhan id tu client) nen khong can permission quan tri.
func (pc *PermissionChecker) MyPermissions(c *fiber.Ctx) error {
	userID, ok := localsUUID(c, "user_id")
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"success": false, "message": "unauthorized"})
	}
	activeRole, activeOrgID := ActorScope(c)
	perms, err := pc.GrantedPermissions(c.Context(), userID, activeRole, activeOrgID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"success": false, "message": "failed to resolve permissions"})
	}
	return c.JSON(fiber.Map{"success": true, "message": "ok", "data": fiber.Map{"permissions": perms}})
}
