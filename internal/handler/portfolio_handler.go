package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

type PortfolioHandler struct {
	svc *service.PortfolioService
}

func NewPortfolioHandler(svc *service.PortfolioService) *PortfolioHandler {
	return &PortfolioHandler{svc: svc}
}

func portfolioUserID(c *fiber.Ctx) (uuid.UUID, error) {
	id, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, &apperr.KnownError{Status: 401, Code: "ERR_UNAUTHORIZED", Message: "Vui lòng đăng nhập."}
	}
	return id, nil
}

func (h *PortfolioHandler) GetMe(c *fiber.Ctx) error {
	userID, err := portfolioUserID(c)
	if err != nil {
		return respondAIError(c, err)
	}
	res, err := h.svc.GetMe(c.Context(), userID)
	if err != nil {
		return respondAIError(c, err)
	}
	return c.JSON(fiber.Map{"data": res})
}

func (h *PortfolioHandler) Chat(c *fiber.Ctx) error {
	userID, err := portfolioUserID(c)
	if err != nil {
		return respondAIError(c, err)
	}
	var req service.PortfolioChatRequest
	if c.BodyParser(&req) != nil {
		return aiBadBody(c)
	}
	res, err := h.svc.Chat(c.Context(), userID, req)
	if err != nil {
		return respondAIError(c, err)
	}
	return c.JSON(fiber.Map{"data": res})
}

func (h *PortfolioHandler) SaveMe(c *fiber.Ctx) error {
	userID, err := portfolioUserID(c)
	if err != nil {
		return respondAIError(c, err)
	}
	var doc service.PortfolioDocument
	if c.BodyParser(&doc) != nil {
		return aiBadBody(c)
	}
	saved, err := h.svc.SaveDocument(c.Context(), userID, doc)
	if err != nil {
		return respondAIError(c, err)
	}
	return c.JSON(fiber.Map{"data": saved})
}
