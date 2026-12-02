package router

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

const (
	parentPaymentIdempotencyTTL        = 24 * time.Hour
	parentPaymentIdempotencyPendingTTL = 2 * time.Minute
)

// SetupParentTuitionRoutes (Discord #8): phụ huynh xem, mua cho con và trả hộ đơn của con. File riêng (không sửa
// parent_dashboard_router.go mà lane khác đang đụng). KHÔNG gắn parentCannotPurchase: đây là đường thanh toán hộ có kiểm
// liên kết, C6 (phụ huynh không tự mua) vẫn nằm nguyên ở /orders.
func SetupParentTuitionRoutes(api fiber.Router, cfg *config.Config, h *handler.ParentTuitionHandler, rdb *redis.Client) {
	orders := api.Group("/parent/children/:id/orders", middleware.AuthMiddleware(cfg, rdb))
	orders.Get("/", h.ListChildOrders)
	// Phụ huynh mua ngay cho con (không qua giỏ). Chống gửi lại: Idempotency-Key bắt buộc, OrderService giữ key theo
	// (con, phụ huynh) nên gửi lại trả đúng đơn đã tạo.
	orders.Post("/", requireIdempotencyKey(), h.CreateChildOrder)
	orders.Get("/:orderId", h.GetChildOrder)
	orders.Post("/:orderId/payment-intent", requireIdempotencyKey(), parentPaymentIdempotency(rdb), h.CreatePaymentIntent)
	orders.Get("/:orderId/payment-status", h.GetPaymentStatus)
	orders.Post("/:orderId/check-payment", h.CheckPayment)
	orders.Get("/:orderId/receipt", h.DownloadReceipt)
	// Phụ huynh huỷ đơn chính mình đã mua cho con (con không huỷ được đơn đó).
	orders.Post("/:orderId/cancel", h.CancelChildOrder)
}

// requireIdempotencyKey: route thanh toán hộ BẮT BUỘC Idempotency-Key (middleware Idempotency coi thiếu header là hành
// vi cũ, không chống gửi lại).
// maxIdempotencyKeyLen: như middleware.Idempotency (idempotencyMaxKeyLen).
const maxIdempotencyKeyLen = 128

func requireIdempotencyKey() fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := strings.TrimSpace(c.Get(middleware.IdempotencyKeyHeader))
		if key == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"code":    "ERR_IDEMPOTENCY_KEY_REQUIRED",
				"message": "Thiếu header Idempotency-Key cho yêu cầu thanh toán.",
			})
		}
		// Cùng giới hạn với middleware.Idempotency. Key được lưu (đơn mua cho con: kèm tiền tố phụ huynh) vào cột
		// varchar(255), key quá dài từng thành lỗi DB 500.
		if len(key) > maxIdempotencyKeyLen {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
				"code":    "IDEMPOTENCY_KEY_INVALID",
				"message": "Idempotency-Key quá dài (tối đa 128 ký tự).",
			})
		}
		return c.Next()
	}
}

// parentPaymentIdempotency: cùng key của cùng phụ huynh trong 24h trả lại nguyên kết quả lần đầu. Chỉ lưu kết quả 2xx;
// lỗi (đơn hết hạn, không có quyền...) nhả khoá để thử lại cùng key sau khi sửa.
func parentPaymentIdempotency(rdb *redis.Client) fiber.Handler {
	return middleware.Idempotency(rdb, middleware.IdempotencyConfig{
		KeyPrefix:  "idem:parent-payment-intent",
		TTL:        parentPaymentIdempotencyTTL,
		PendingTTL: parentPaymentIdempotencyPendingTTL,
		// Scope gồm cả đơn: thân request không chứa id đơn, nên thiếu phần này thì cùng key gửi cho đơn khác sẽ bị
		// phát lại kết quả của đơn trước.
		Scope: func(c *fiber.Ctx) string {
			if id, ok := c.Locals("user_id").(uuid.UUID); ok && id != uuid.Nil {
				return id.String() + ":" + c.Params("id") + ":" + c.Params("orderId")
			}
			return ""
		},
		Took: func(c *fiber.Ctx) bool {
			status := c.Response().StatusCode()
			return status >= 200 && status < 300
		},
	})
}
