package handler

// org_wallet_handler.go (ORG-3.1, ORG-3.2): ví doanh thu của tổ chức, chỉ đọc. Router đã đòi quyền tổ chức trên đúng
// :organization_id (RequireOrgAnyPermission), nên handler chỉ phân tích tham số.

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

type OrgWalletHandler struct {
	svc *service.OrgWalletService
}

func NewOrgWalletHandler(svc *service.OrgWalletService) *OrgWalletHandler {
	return &OrgWalletHandler{svc: svc}
}

// GetWallet GET /organizations/:organization_id/wallet
func (h *OrgWalletHandler) GetWallet(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	out, err := h.svc.GetWallet(c.Context(), orgID)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// ListTransactions GET /organizations/:organization_id/wallet/transactions?page=1&limit=20
func (h *OrgWalletHandler) ListTransactions(c *fiber.Ctx) error {
	orgID, err := orgBranchParam(c, "organization_id", "Mã tổ chức")
	if orgID == uuid.Nil {
		return err
	}
	page, limit := parsePagination(c)
	out, err := h.svc.ListTransactions(c.Context(), orgID, page, limit)
	if err != nil {
		return orgBranchFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}
