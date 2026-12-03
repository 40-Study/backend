package handler

import (
	"slices"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// WalletHandler handles /api/wallet routes
type WalletHandler struct {
	walletService service.WalletServiceInterface
}

func NewWalletHandler(walletService service.WalletServiceInterface) *WalletHandler {
	return &WalletHandler{walletService: walletService}
}

// ─── Student endpoints ──────────────────────────────────────────────────────

// GetWallet - GET /api/wallet/me
func (h *WalletHandler) GetWallet(c *fiber.Ctx) error {
	userID, err := parseUserID(c)
	if err != nil {
		return err
	}

	wallet, err := h.walletService.GetWallet(c.Context(), userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"code":    "ERR_GET_WALLET",
			"message": err.Error(),
		})
	}

	return c.JSON(wallet)
}

// GetTransactions - GET /api/wallet/transactions?type=income|expense&page=1&limit=20
func (h *WalletHandler) GetTransactions(c *fiber.Ctx) error {
	userID, err := parseUserID(c)
	if err != nil {
		return err
	}

	txType := c.Query("type", "")
	page, limit := parsePagination(c)

	result, err := h.walletService.GetTransactions(c.Context(), userID, txType, page, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"code":    "ERR_GET_TRANSACTIONS",
			"message": err.Error(),
		})
	}

	return c.JSON(result)
}

// ─── Teacher endpoints ──────────────────────────────────────────────────────

// GetTeacherWallet - GET /api/wallet/teacher/me
func (h *WalletHandler) GetTeacherWallet(c *fiber.Ctx) error {
	userID, err := parseUserID(c)
	if err != nil {
		return err
	}

	wallet, err := h.walletService.GetTeacherWallet(c.Context(), userID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"code":    "ERR_GET_TEACHER_WALLET",
			"message": err.Error(),
		})
	}

	return c.JSON(wallet)
}

// GetTeacherTransactions - GET /api/wallet/teacher/transactions?type=income|refund&status=<order status>&page=1&limit=20
// Default scope: entries of completed and refunded orders (money that moved). type=income = sale
// entries of completed orders (legacy meaning) unless status is given, type=refund = refund entries
// (any other value = both, as before). status narrows to
// one order status (any of model.OrderStatuses, e.g. pending to list unpaid orders).
func (h *WalletHandler) GetTeacherTransactions(c *fiber.Ctx) error {
	userID, err := parseUserID(c)
	if err != nil {
		return err
	}

	filter := repository.TeacherTransactionFilter{}
	switch c.Query("type", "") {
	case "income":
		filter.EntryType = repository.TeacherEntrySale
	case "refund":
		filter.EntryType = repository.TeacherEntryRefund
	}
	if status := c.Query("status", ""); status != "" {
		if !slices.Contains(model.OrderStatuses, status) {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"code":    "ERR_INVALID_STATUS",
				"message": "status must be one of the order statuses",
			})
		}
		filter.OrderStatuses = []string{status}
	} else if filter.EntryType == repository.TeacherEntrySale {
		// Giữ nghĩa cũ của type=income (đơn completed); muốn cả thu nhập của đơn đã hoàn thì gửi status.
		filter.OrderStatuses = []string{"completed"}
	}
	page, limit := parsePagination(c)

	result, err := h.walletService.GetTeacherTransactions(c.Context(), userID, filter, page, limit)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"code":    "ERR_GET_TEACHER_TRANSACTIONS",
			"message": err.Error(),
		})
	}

	return c.JSON(result)
}

// UpdateBankInfo - PUT /api/wallet/teacher/bank-info
func (h *WalletHandler) UpdateBankInfo(c *fiber.Ctx) error {
	userID, err := parseUserID(c)
	if err != nil {
		return err
	}

	var req dto.UpdateBankInfoRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_BODY",
			"message": "Invalid request body",
		})
	}

	normalizeBankInfo(&req)
	if errs := bankInfoErrors(req); len(errs) > 0 {
		return fieldValidationFailed(c, errs...)
	}

	if err := h.walletService.UpdateBankInfo(c.Context(), userID, req); err != nil {
		return RespondServiceError(c, err, "Không lưu được tài khoản nhận tiền. Vui lòng thử lại.")
	}

	return c.JSON(fiber.Map{"message": "Bank info updated"})
}

// ─── Helpers ────────────────────────────────────────────────────────────────

func parseUserID(c *fiber.Ctx) (uuid.UUID, error) {
	raw := c.Locals("user_id")
	if raw == nil {
		c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"code":    "ERR_UNAUTHORIZED",
			"message": "Unauthorized",
		})
		return uuid.Nil, fiber.ErrUnauthorized
	}

	switch v := raw.(type) {
	case uuid.UUID:
		return v, nil
	case string:
		parsed, err := uuid.Parse(v)
		if err != nil {
			c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"code":    "ERR_INVALID_USER",
				"message": "Invalid user ID",
			})
			return uuid.Nil, fiber.ErrBadRequest
		}
		return parsed, nil
	default:
		c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"code":    "ERR_INVALID_USER",
			"message": "Invalid user ID type",
		})
		return uuid.Nil, fiber.ErrBadRequest
	}
}

func parsePagination(c *fiber.Ctx) (int, int) {
	// limit quá trần 100 bị KẸP về 100 (không reset về 20) để metadata limit/total_pages khớp số dòng thật.
	page, _ := strconv.Atoi(c.Query("page", "1"))
	limit, _ := strconv.Atoi(c.Query("limit", "20"))
	return utils.NormalizePagination(page, limit)
}
