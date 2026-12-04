package handler

import (
	"errors"
	"log"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type UserOrganizationRoleHandlerInterface interface {
	GetMyOrgRoles(c *fiber.Ctx) error
	GetUserOrgRoles(c *fiber.Ctx) error
	AssignOrgRolesToUser(c *fiber.Ctx) error
	RevokeOrgRoleFromUser(c *fiber.Ctx) error
	GetUsersWithOrgRoleSimple(c *fiber.Ctx) error
	GetOrganizationMembers(c *fiber.Ctx) error
	GetUsersWithOrgRole(c *fiber.Ctx) error
}

type UserOrganizationRoleHandler struct {
	service     service.UserOrganizationRoleServiceInterface
	permChecker *middleware.PermissionChecker
}

func NewUserOrganizationRoleHandler(service service.UserOrganizationRoleServiceInterface, permChecker *middleware.PermissionChecker) *UserOrganizationRoleHandler {
	return &UserOrganizationRoleHandler{service: service, permChecker: permChecker}
}

// GetMyOrgRoles lay organization roles cua chinh minh
// GET /me/org-roles
func (h *UserOrganizationRoleHandler) GetMyOrgRoles(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var orgID *uuid.UUID
	orgIDStr := c.Query("org_id")
	if orgIDStr != "" {
		parsed, err := uuid.Parse(orgIDStr)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"message": "Invalid organization ID format",
			})
		}
		orgID = &parsed
	}

	roles, err := h.service.GetMyOrgRoles(c.Context(), userID, orgID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to get organization roles",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Success",
		"data":    roles,
	})
}

// GetUserOrgRoles lay organization roles cua mot user
// GET /users/:user_id/org-roles
func (h *UserOrganizationRoleHandler) GetUserOrgRoles(c *fiber.Ctx) error {
	userIDStr := c.Params("user_id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid user ID",
			"error":   err.Error(),
		})
	}

	status := c.Query("status")

	// S6: chỉ thấy vai trò trong tổ chức đang active của mình (admin thì thấy hết).
	callerID, _ := c.Locals("user_id").(uuid.UUID)
	var activeOrgID *uuid.UUID
	if orgID, ok := c.Locals("active_org_id").(uuid.UUID); ok {
		activeOrgID = &orgID
	}
	isAdmin := isAdminActor(c, h.permChecker, callerID)

	result, err := h.service.GetUserOrgRoles(c.Context(), userID, status, activeOrgID, isAdmin)
	if err != nil {
		httpStatus := fiber.StatusInternalServerError
		if err.Error() == "user not found" {
			httpStatus = fiber.StatusNotFound
		}
		if errors.Is(err, service.ErrOrgRoleForbidden) {
			httpStatus = fiber.StatusForbidden
		}
		return c.Status(httpStatus).JSON(fiber.Map{
			"message": "Failed to retrieve user organization roles",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Success",
		"data":    result,
	})
}

// AssignOrgRolesToUser gan organization roles cho user
// POST /users/:user_id/org-roles
func (h *UserOrganizationRoleHandler) AssignOrgRolesToUser(c *fiber.Ctx) error {
	userIDStr := c.Params("user_id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid user ID",
			"error":   err.Error(),
		})
	}

	var req dto.AssignOrgRolesToUserDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid request body",
			"error":   err.Error(),
		})
	}

	if validationErrors := utils.ValidateStruct(req); len(validationErrors) > 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Validation failed",
			"errors":  validationErrors,
		})
	}

	granterID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || granterID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "User not authenticated",
		})
	}

	// H-01 residual: organization_id nằm trong body, so với active_org_id ở tầng service.
	var activeOrgID *uuid.UUID
	if orgID, ok := c.Locals("active_org_id").(uuid.UUID); ok {
		activeOrgID = &orgID
	}
	isAdmin := isAdminActor(c, h.permChecker, granterID)

	result, err := h.service.AssignOrgRolesToUser(c.Context(), userID, req, granterID, activeOrgID, isAdmin)
	if handled, sendErr := respondIfKnownError(c, err); handled { // USE_OWNERSHIP_TRANSFER...
		return sendErr
	}
	if errors.Is(err, service.ErrOrgRoleAlreadyAssigned) {
		// Mã ổn định để web dịch; message/error đã là tiếng Việt nên hiện đúng cả khi web chưa có bản dịch.
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"message": err.Error(),
			"error":   err.Error(),
			"code":    "ORG_ROLE_ALREADY_ASSIGNED",
		})
	}
	if err != nil {
		status := fiber.StatusInternalServerError
		errMsg := err.Error()
		if errMsg == "user not found" || errMsg == "organization not found" ||
			strings.Contains(errMsg, "role not found") || strings.Contains(errMsg, "role is not active") ||
			strings.Contains(errMsg, "does not belong to this organization") {
			status = fiber.StatusNotFound
		}
		if errMsg == service.ErrOrgRoleForbidden.Error() {
			status = fiber.StatusForbidden
		}
		return c.Status(status).JSON(fiber.Map{
			"message": "Failed to assign organization roles to user",
			"error":   errMsg,
		})
	}

	// organization_id trong body đã được service đối chiếu với tổ chức đang chọn (hoặc người gọi là quản trị hệ thống).
	middleware.SetAuditOrganization(c, req.OrganizationID)
	h.setOrgMemberAuditMeta(c, func() (map[string]any, error) {
		return h.service.OrgMemberAuditMeta(c.Context(), userID, req.OrganizationID, req.RoleIDs)
	})
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Organization roles assigned successfully",
		"data":    result,
	})
}

// RevokeOrgRoleFromUser thu hoi organization role tu user
// DELETE /users/:user_id/org-roles/:org_role_id
func (h *UserOrganizationRoleHandler) RevokeOrgRoleFromUser(c *fiber.Ctx) error {
	userIDStr := c.Params("user_id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid user ID format",
		})
	}

	orgRoleIDStr := c.Params("org_role_id")
	orgRoleID, err := uuid.Parse(orgRoleIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid organization role ID format",
		})
	}

	revokerID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || revokerID == uuid.Nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"message": "Unauthorized",
		})
	}

	var activeOrgID *uuid.UUID
	if orgID, ok := c.Locals("active_org_id").(uuid.UUID); ok {
		activeOrgID = &orgID
	}
	isAdmin := isAdminActor(c, h.permChecker, revokerID)

	// GD0 B0c: tổ chức của dòng nhật ký lấy từ chính bản gán (tra trước khi thu hồi), không phụ thuộc metadata tên.
	// Chỉ được ghi khi thu hồi thành công, tức service đã kiểm người gọi được thao tác trong tổ chức đó.
	if orgID, lookupErr := h.service.AssignmentOrganizationID(c.Context(), orgRoleID); lookupErr != nil {
		log.Printf("[Audit] KHÔNG tra được tổ chức của bản gán %s: %v", orgRoleID, lookupErr)
	} else if orgID != nil {
		middleware.SetAuditOrganization(c, *orgID)
	}
	err = h.service.RevokeOrgRoleFromUser(c.Context(), userID, orgRoleID, revokerID, activeOrgID, isAdmin)
	if handled, sendErr := respondIfKnownError(c, err); handled { // USE_OWNERSHIP_TRANSFER, LAST_ORG_OWNER
		return sendErr
	}
	if err != nil {
		status := fiber.StatusInternalServerError
		errMsg := err.Error()
		if errMsg == "user not found" ||
			errMsg == "organization role assignment not found" ||
			errMsg == "role assignment does not belong to this user" {
			status = fiber.StatusNotFound
		}
		if errMsg == "organization role already inactive for this user" {
			status = fiber.StatusBadRequest
		}
		if errMsg == service.ErrOrgRoleForbidden.Error() {
			status = fiber.StatusForbidden
		}
		return c.Status(status).JSON(fiber.Map{
			"message": "Failed to revoke organization role",
			"error":   errMsg,
		})
	}

	// Dòng gán vẫn còn (chỉ chuyển inactive) nên đọc metadata sau khi thu hồi được.
	h.setOrgMemberAuditMeta(c, func() (map[string]any, error) {
		return h.service.OrgAssignmentAuditMeta(c.Context(), orgRoleID)
	})
	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Organization role revoked successfully",
	})
}

// setOrgMemberAuditMeta (QA4-A02) gắn metadata cho dòng nhật ký. Thao tác đã commit, nên đọc metadata lỗi
// chỉ ghi log lớn tiếng (dòng nhật ký vẫn được ghi, thiếu metadata), không biến thành lỗi cho người dùng.
func (h *UserOrganizationRoleHandler) setOrgMemberAuditMeta(c *fiber.Ctx, read func() (map[string]any, error)) {
	meta, err := read()
	if err != nil {
		log.Printf("[Audit] KHÔNG đọc được metadata vai trò tổ chức %s %s: %v", c.Method(), c.Path(), err)
		return
	}
	middleware.SetAuditMeta(c, meta)
}

// GetUsersWithOrgRoleSimple lay users theo organization role
// GET /org-roles/:role_id/users
func (h *UserOrganizationRoleHandler) GetUsersWithOrgRoleSimple(c *fiber.Ctx) error {
	roleIDStr := c.Params("role_id")
	roleID, err := uuid.Parse(roleIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid role ID",
			"error":   err.Error(),
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)
	status := c.Query("status")

	callerID, _ := c.Locals("user_id").(uuid.UUID)
	var activeOrgID *uuid.UUID
	if orgID, ok := c.Locals("active_org_id").(uuid.UUID); ok {
		activeOrgID = &orgID
	}
	isAdmin := isAdminActor(c, h.permChecker, callerID)

	result, err := h.service.GetUsersWithOrgRoleByRoleID(c.Context(), roleID, page, pageSize, status, activeOrgID, isAdmin)
	if err != nil {
		httpStatus := fiber.StatusInternalServerError
		if err.Error() == "organization role not found" {
			httpStatus = fiber.StatusNotFound
		}
		if errors.Is(err, service.ErrNotRoleOrgMember) {
			httpStatus = fiber.StatusForbidden
		}
		return c.Status(httpStatus).JSON(fiber.Map{
			"message": "Failed to retrieve users with role",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Success",
		"data":    result,
	})
}

// GetOrganizationMembers lay thanh vien cua organization
// GET /organizations/:organization_id/members
func (h *UserOrganizationRoleHandler) GetOrganizationMembers(c *fiber.Ctx) error {
	organizationIDStr := c.Params("organization_id")
	organizationID, err := uuid.Parse(organizationIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid organization ID",
			"error":   err.Error(),
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)
	status := c.Query("status")

	result, err := h.service.GetOrganizationMembers(c.Context(), organizationID, page, pageSize, status)
	if err != nil {
		httpStatus := fiber.StatusInternalServerError
		if err.Error() == "organization not found" {
			httpStatus = fiber.StatusNotFound
		}
		return c.Status(httpStatus).JSON(fiber.Map{
			"message": "Failed to retrieve organization members",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Success",
		"data":    result,
	})
}

// GetUsersWithOrgRole lay users theo role trong organization
// GET /organizations/:organization_id/roles/:role_id/users
func (h *UserOrganizationRoleHandler) GetUsersWithOrgRole(c *fiber.Ctx) error {
	organizationIDStr := c.Params("organization_id")
	organizationID, err := uuid.Parse(organizationIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid organization ID",
			"error":   err.Error(),
		})
	}

	roleIDStr := c.Params("role_id")
	roleID, err := uuid.Parse(roleIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Invalid role ID",
			"error":   err.Error(),
		})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)
	status := c.Query("status")

	result, err := h.service.GetUsersWithOrgRole(c.Context(), roleID, organizationID, page, pageSize, status)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"message": "Failed to retrieve users with role",
			"error":   err.Error(),
		})
	}

	return c.Status(fiber.StatusOK).JSON(fiber.Map{
		"message": "Success",
		"data":    result,
	})
}

// LookupUserByEmail (QA-C-01): GET /organizations/:organization_id/user-lookup?email= — chủ tổ chức tìm người để thêm vào
// tổ chức (GET /users chỉ dành cho quản trị hệ thống). Quyền: RequireOrgPermission ORG_MEMBERS_MANAGE ở router.
func (h *UserOrganizationRoleHandler) LookupUserByEmail(c *fiber.Ctx) error {
	user, err := h.service.LookupUserByEmail(c.Context(), c.Query("email"))
	switch {
	case errors.Is(err, service.ErrLookupEmailInvalid):
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "INVALID_EMAIL", "message": err.Error()})
	case errors.Is(err, service.ErrLookupUserNotFound):
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": "USER_NOT_FOUND", "message": err.Error()})
	case err != nil:
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"message": "Failed to look up user", "error": err.Error()})
	}
	return c.Status(fiber.StatusOK).JSON(fiber.Map{"message": "Success", "data": user})
}
