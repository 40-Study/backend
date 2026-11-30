package handler

import (
	"errors"
	"log"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/apperr"
)

// RespondServiceError (review vòng 2, MAJOR — PR #69, mục C): trước đây nhiều handler (cart,
// review) trả nguyên văn err.Error() của tầng service/repository ra JSON response — kể cả lỗi hạ
// tầng không xác định (DB, GORM, ...), có thể lộ chi tiết nội bộ cho client.
//
// Chỉ trả nguyên văn message khi err là *apperr.KnownError (lỗi nghiệp vụ đã biết: validate/
// không tìm thấy/đã tồn tại/không có quyền) — dùng đúng Status của nó. Mọi err khác (không xác
// định) bị chặn lại: log phía server, trả 500 với genericMessage chung, KHÔNG bao giờ đưa
// err.Error() của nó vào response.
func RespondServiceError(c *fiber.Ctx, err error, genericMessage string) error {
	var known *apperr.KnownError
	if errors.As(err, &known) {
		return c.Status(known.Status).JSON(knownErrorBody(known))
	}

	log.Printf("[ERROR] %s %s: %v", c.Method(), c.Path(), err)
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
		"code":    "ERR_INTERNAL",
		"message": genericMessage,
	})
}

// respondIfKnownError: lỗi nghiệp vụ đã biết (apperr.KnownError) -> trả đúng status/code/message của nó và báo handled=true;
// mọi lỗi khác trả handled=false để handler giữ nguyên cách trả cũ (nhánh lỗi chung của nó). Dùng cho handler auth, nơi các
// lỗi cũ vẫn có dạng {message, error} mà web đang đọc nên chưa thể chuyển hết sang RespondServiceError.
func respondIfKnownError(c *fiber.Ctx, err error) (handled bool, sendErr error) {
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		return false, nil
	}
	return true, c.Status(known.Status).JSON(knownErrorBody(known))
}

// knownErrorBody: {message, code?, ...Fields} của một lỗi nghiệp vụ đã biết; Fields không bao giờ ghi đè message/code.
func knownErrorBody(known *apperr.KnownError) fiber.Map {
	body := fiber.Map{}
	for k, v := range known.Fields {
		body[k] = v
	}
	body["message"] = known.Message
	if known.Code != "" {
		body["code"] = known.Code
	}
	return body
}

// invalidIDResponse: 400 {code: ERR_INVALID_ID, message} cho id trên URL/query sai định dạng; message tiếng Việt nêu đối tượng,
// không bao giờ chứa lỗi parse của Go (vd "invalid UUID length: 14").
func invalidIDResponse(c *fiber.Ctx, message string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_ID", "message": message})
}

// notFoundResponse: 404 {code: ERR_NOT_FOUND, message} (cùng mã apperr.NotFound mang theo).
func notFoundResponse(c *fiber.Ctx, message string) error {
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"code": apperr.NotFoundCode, "message": message})
}
