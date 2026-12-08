package handler

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
)

// QuestionRadarService: phần LiveQuestionRadarService mà handler dùng.
type QuestionRadarService interface {
	Radar(ctx context.Context, actor, sessionID uuid.UUID, since *time.Time) (*dto.QuestionRadarDTO, error)
}

type QuestionRadarHandler struct {
	svc QuestionRadarService
}

func NewQuestionRadarHandler(svc QuestionRadarService) *QuestionRadarHandler {
	return &QuestionRadarHandler{svc: svc}
}

// GetQuestionRadar godoc
// @Summary Radar câu hỏi trong chat của buổi live
// @Description Gom các câu hỏi học sinh gõ vào chat thành chủ đề kèm số lượng (AI, hoặc gom từ khoá khi AI chưa sẵn sàng: mode "fallback"). Chỉ giảng viên quản trị buổi. Kết quả AI dùng chung cho mọi giảng viên của buổi, cache 20 giây theo (buổi, since, tin mới nhất); tối đa 6 lần tính mới mỗi phút mỗi giảng viên (429 QUESTION_RADAR_RATE_LIMITED).
// @Tags livestream
// @Produce json
// @Param id path string true "ID buổi livestream"
// @Param since query string false "Chỉ xét tin nhắn sau mốc này (RFC3339, nên gửi giờ UTC dạng 2026-12-08T02:30:00Z; độ lệch +07:00 phải mã hoá %2B); bỏ trống = cả buổi"
// @Success 200 {object} dto.QuestionRadarDTO
// @Failure 400 {object} map[string]string
// @Failure 403 {object} map[string]string
// @Failure 404 {object} map[string]string
// @Failure 429 {object} map[string]string
// @Router /livestream/{id}/question-radar [get]
func (h *QuestionRadarHandler) GetQuestionRadar(c *fiber.Ctx) error {
	sessionID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}
	userID, done := callerOrUnauthorized(c)
	if done {
		return nil
	}
	var since *time.Time
	if raw := c.Query("since"); raw != "" {
		t, err := service.ParseRadarSince(raw)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"message": "Validation failed", "error": "since phải là thời điểm RFC3339"})
		}
		since = &t
	}
	result, err := h.svc.Radar(c.Context(), userID, sessionID, since)
	if err != nil {
		return respondForbiddenOrError(c, err)
	}
	return c.JSON(fiber.Map{"data": result})
}
