package middleware

import (
	"fmt"

	"github.com/gofiber/fiber/v2"
)

// MaxBodyBytes: giới hạn kích thước body RIÊNG cho một route, nhỏ hơn BodyLimit toàn app (fiber_config.go). Trả 413
// {message, code: "PAYLOAD_TOO_LARGE"} trước khi handler unmarshal — route nhận dữ liệu thô liên tục (vd lô sự kiện
// learning session, tối đa 200 sự kiện ~ vài chục KB) không nên nuốt cả body cỡ upload file vào json.Unmarshal.
// Kiểm cả Content-Length khai báo lẫn độ dài thật (client có thể không gửi / gửi sai Content-Length).
func MaxBodyBytes(limit int) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if c.Request().Header.ContentLength() > limit || len(c.Body()) > limit {
			return c.Status(fiber.StatusRequestEntityTooLarge).JSON(fiber.Map{
				"code":    "PAYLOAD_TOO_LARGE",
				"message": fmt.Sprintf("Dữ liệu gửi lên vượt quá %d KB.", limit/1024),
			})
		}
		return c.Next()
	}
}
