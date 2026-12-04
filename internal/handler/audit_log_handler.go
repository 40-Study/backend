package handler

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// AuditLogHandler: đọc nhật ký hoạt động quản trị (contract C2). Ghi nhật ký KHÔNG đi qua handler
// này mà qua middleware.Audit gắn ở từng route quản trị.
type AuditLogHandler struct {
	svc service.AuditLogServiceInterface
}

func NewAuditLogHandler(svc service.AuditLogServiceInterface) *AuditLogHandler {
	return &AuditLogHandler{svc: svc}
}

// List GET /api/admin/audit-logs (toàn hệ thống) và GET /api/organizations/:organization_id/audit-logs (GD0 B0c).
// Route tổ chức có param organization_id (đã được RequireOrgPermission(..., "ORG_AUDIT_VIEW") phân quyền): bộ lọc bị ÉP
// về đúng tổ chức đó, query không có cách nào ghi đè; bộ lọc actor/action/ngày giữ nguyên.
func (h *AuditLogHandler) List(c *fiber.Ctx) error {
	var q dto.AuditLogFilterDTO
	if err := c.QueryParser(&q); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"message": "Bộ lọc nhật ký không hợp lệ", "code": "INVALID_FILTER",
		})
	}
	list := h.svc.List
	if raw := c.Params("organization_id"); raw != "" {
		orgID, err := uuid.Parse(raw)
		if err != nil || orgID == uuid.Nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"message": "organization_id không hợp lệ", "code": "INVALID_ORGANIZATION_ID",
			})
		}
		list = func(ctx context.Context, q dto.AuditLogFilterDTO) (dto.AuditLogListDTO, error) {
			return h.svc.ListForOrganization(ctx, orgID, q)
		}
	}
	result, err := list(c.UserContext(), q)
	if err != nil {
		var bad *service.InvalidAuditFilterError
		if errors.As(err, &bad) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"message": "Bộ lọc nhật ký không hợp lệ: " + bad.Field, "code": "INVALID_FILTER",
			})
		}
		return RespondServiceError(c, err, "Không tải được nhật ký hoạt động")
	}
	return c.JSON(fiber.Map{"message": "success", "data": result})
}

// Actions GET /api/admin/audit-logs/actions — SSOT model.AuditActions cho ô lọc ở web. Trên route tổ chức
// (GET /api/organizations/:organization_id/audit-logs/actions) trả model.OrgAuditActions.
func (h *AuditLogHandler) Actions(c *fiber.Ctx) error {
	if c.Params("organization_id") != "" {
		return c.JSON(fiber.Map{"message": "success", "data": h.svc.OrgActions()})
	}
	return c.JSON(fiber.Map{"message": "success", "data": h.svc.Actions()})
}
