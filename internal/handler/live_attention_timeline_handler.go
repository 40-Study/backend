package handler

import (
	"context"
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/service"
)

// liveAttentionTimelineReader: phần của LiveAttentionTimelineService mà handler dùng.
type liveAttentionTimelineReader interface {
	Get(ctx context.Context, userID, sessionID uuid.UUID) (*service.LiveAttentionTimeline, error)
}

// LiveAttentionTimelineHandler: GET /livestream/:id/attention-timeline. Quyền xét trong LiveAttentionTimelineService.
type LiveAttentionTimelineHandler struct {
	svc liveAttentionTimelineReader
}

func NewLiveAttentionTimelineHandler(svc liveAttentionTimelineReader) *LiveAttentionTimelineHandler {
	return &LiveAttentionTimelineHandler{svc: svc}
}

// Get: lỗi uỷ quyền/không thấy phiên đi theo đường chung của livestream (mã 403 cố định cho web); còn lại là 500 không lộ chi tiết.
func (h *LiveAttentionTimelineHandler) Get(c *fiber.Ctx) error {
	userID, done := callerOrUnauthorized(c)
	if done {
		return nil
	}
	sessionID, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return invalidIDResponse(c, "Mã buổi học không hợp lệ.")
	}
	out, err := h.svc.Get(c.Context(), userID, sessionID)
	if err != nil {
		if service.IsForbiddenErr(err) || errors.Is(err, service.ErrSessionNotFound) || errors.Is(err, service.ErrClassNotFound) {
			return respondForbiddenOrError(c, err)
		}
		return RespondServiceError(c, err, "Không tải được biểu đồ nhịp lớp.")
	}
	return c.JSON(fiber.Map{"data": out})
}
