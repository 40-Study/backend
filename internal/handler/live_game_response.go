package handler

import (
	"errors"
	"log"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/service"
)

// Lane BE-LIVE-GAME (C3). Lỗi có MỘT mã ổn định, trả ở cả "code" (quy ước handler hiện có) lẫn "error" (contract C3:
// `{ "message", "error": "<CODE>" }`), để web đọc được theo cách nào cũng đúng. Lỗi hạ tầng không lộ err.Error().
func liveGameFail(c *fiber.Ctx, status int, code, message string) error {
	return c.Status(status).JSON(fiber.Map{"message": message, "code": code, "error": code})
}

func liveGameOK(c *fiber.Ctx, data interface{}) error {
	return c.JSON(fiber.Map{"message": "success", "data": data})
}

func respondLiveGameError(c *fiber.Ctx, err error) error {
	if handled, resp := respondPartnerLocked(c, err); handled {
		return resp
	}
	switch {
	case errors.Is(err, service.ErrRecordingUnavailable), errors.Is(err, service.ErrEgressNotConfigured):
		return liveGameFail(c, fiber.StatusServiceUnavailable, "RECORDING_UNAVAILABLE", service.ErrRecordingUnavailable.Error())
	case errors.Is(err, service.ErrRecordingActive):
		return liveGameFail(c, fiber.StatusConflict, "RECORDING_ACTIVE", err.Error())
	case errors.Is(err, service.ErrNoOpenRecording):
		return liveGameFail(c, fiber.StatusNotFound, apperr.NotFoundCode, err.Error())
	case service.IsForbiddenErr(err):
		return liveGameFail(c, fiber.StatusForbidden, service.ForbiddenCode(err), "Bạn không có quyền thực hiện thao tác này với buổi học.")
	case errors.Is(err, service.ErrSessionNotFound), errors.Is(err, service.ErrClassNotFound):
		return liveGameFail(c, fiber.StatusNotFound, apperr.NotFoundCode, "Không tìm thấy buổi học.")
	case errors.Is(err, service.ErrClassArchived):
		return liveGameFail(c, fiber.StatusConflict, "CLASS_ARCHIVED", "Lớp đã lưu trữ, chỉ được xem. Hãy mở lại lớp để thay đổi.")
	case errors.Is(err, service.ErrLivestreamStateConflict):
		return liveGameFail(c, fiber.StatusConflict, "LIVESTREAM_STATE_CONFLICT", err.Error())
	}
	var known *apperr.KnownError
	if errors.As(err, &known) {
		code := known.Code
		if code == "" {
			code = "ERR_REQUEST"
		}
		return liveGameFail(c, known.Status, code, known.Message)
	}
	log.Printf("[ERROR] %s %s: %v", c.Method(), c.Path(), err)
	return liveGameFail(c, fiber.StatusInternalServerError, "ERR_INTERNAL", internalErrorMessage)
}

// respondRecordingWriteError: như respondLiveGameError, nhưng lớp lưu trữ có câu riêng cho thêm / lưu / xoá bản ghi.
func respondRecordingWriteError(c *fiber.Ctx, err error) error {
	if errors.Is(err, service.ErrClassArchived) {
		return liveGameFail(c, fiber.StatusConflict, "CLASS_ARCHIVED", "Lớp đã lưu trữ, không thể thay đổi bản ghi.")
	}
	return respondLiveGameError(c, err)
}

// liveGameUser: user_id từ AuthMiddleware; ok=false nghĩa là đã ghi 401.
func liveGameUser(c *fiber.Ctx) (uuid.UUID, bool) {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok || userID == uuid.Nil {
		_ = liveGameFail(c, fiber.StatusUnauthorized, "UNAUTHORIZED", "Bạn cần đăng nhập.")
		return uuid.Nil, false
	}
	return userID, true
}

// liveGameParamID: id trên URL không phải UUID thì không trỏ tới gì -> 404 (cùng cách các handler khác).
func liveGameParamID(c *fiber.Ctx, name, notFoundMsg string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Params(name))
	if err != nil {
		_ = liveGameFail(c, fiber.StatusNotFound, apperr.NotFoundCode, notFoundMsg)
		return uuid.Nil, false
	}
	return id, true
}
