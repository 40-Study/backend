package handler

import (
	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/service"
)

type ContentSearchHandler struct {
	service *service.ContentSearchService
}

func NewContentSearchHandler(s *service.ContentSearchService) *ContentSearchHandler {
	return &ContentSearchHandler{service: s}
}

// SearchLessons GET /search/lessons?keyword=&page=&page_size= (công khai).
func (h *ContentSearchHandler) SearchLessons(c *fiber.Ctx) error {
	out, err := h.service.SearchLessons(c.Context(), c.Query("keyword"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(fiber.Map{"message": "Lessons retrieved successfully", "data": out})
}

// SearchQuizzes GET /search/quizzes?keyword=&page=&page_size= (công khai).
func (h *ContentSearchHandler) SearchQuizzes(c *fiber.Ctx) error {
	out, err := h.service.SearchQuizzes(c.Context(), c.Query("keyword"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(fiber.Map{"message": "Quizzes retrieved successfully", "data": out})
}
