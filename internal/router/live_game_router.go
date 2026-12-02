package router

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
)

const (
	// Trùng key trong 24 giờ trả lại kết quả lần đầu: đủ cho mọi lần bấm lại/mạng chập chờn của một lần mua.
	liveGameIdempotencyTTL = 24 * time.Hour
	// Giữ khoá "đang chạy" tối đa 1 phút phòng tiến trình chết giữa chừng; một giao dịch xu chạy dưới 1 giây.
	liveGameIdempotencyPendingTTL = time.Minute
)

// liveGameIdempotency: Idempotency-Key cho các thao tác tiêu xu. Chỉ phản hồi 2xx là "đã có tác dụng" — 409 thiếu xu/hết
// hàng không đổi gì nên nhả khoá, cho phép thử lại cùng key sau khi nạp xu.
func liveGameIdempotency(rdb *redis.Client, prefix string) fiber.Handler {
	return middleware.Idempotency(rdb, middleware.IdempotencyConfig{
		KeyPrefix:  prefix,
		TTL:        liveGameIdempotencyTTL,
		PendingTTL: liveGameIdempotencyPendingTTL,
		Scope: func(c *fiber.Ctx) string {
			if id, ok := c.Locals("user_id").(uuid.UUID); ok && id != uuid.Nil {
				return id.String()
			}
			return ""
		},
		Took: func(c *fiber.Ctx) bool {
			status := c.Response().StatusCode()
			return status >= 200 && status < 300
		},
	})
}

// SetupLiveGameRoutes (lane BE-LIVE-GAME, contract C3). Đăng ký riêng (app/live_game_routes.go) thay vì thêm tham số vào
// SetupAllRoutes mà nhiều lane đang sửa song song.
func SetupLiveGameRoutes(api fiber.Router, cfg *config.Config, h *handler.LiveGameHandler, rdb *redis.Client, permChecker *middleware.PermissionChecker) {
	auth := middleware.AuthMiddleware(cfg, rdb)
	noParent := middleware.DenyActiveRole("COIN_WALLET_NOT_FOR_PARENT", "Tài khoản phụ huynh không dùng ví xu.", "PARENT")

	// Ghi hình live: quyền host/GV hay thành viên xét trong service (luật phiên live sẵn có).
	api.Post("/livestream/:id/recording/start", auth, h.StartRecording)
	api.Post("/livestream/:id/recording/stop", auth, h.StopRecording)
	api.Get("/livestream/:id/recordings", auth, h.ListRecordings)
	// Bản ghi ngoài (link ClassIn...) cho buổi đã kết thúc, và sao link đó về MinIO ở nền. Quyền như start/stop.
	api.Post("/livestream/:id/recordings/external", auth, h.AddExternalRecording)
	api.Post("/livestream/:id/recordings/:recId/import", auth, h.ImportRecording)
	api.Delete("/livestream/:id/recordings/:recId", auth, h.DeleteExternalRecording)

	// Chuỗi ngày học + đóng băng chuỗi (trừ xu nên cũng chặn phụ huynh như ví xu).
	api.Get("/gamification/streak/me", auth, h.GetMyStreak)
	api.Post("/gamification/streak/freeze/purchase", auth, noParent, liveGameIdempotency(rdb, "idem:streak-freeze"), h.PurchaseStreakFreeze)

	// Cửa hàng đổi xu lấy voucher.
	api.Get("/coins/rewards", auth, noParent, h.ListRewards)
	api.Post("/coins/rewards/:id/redeem", auth, noParent, liveGameIdempotency(rdb, "idem:coin-redeem"), h.RedeemReward)

	// Quản trị phần thưởng: cùng quyền với quản trị gói xu (SYSTEM_SETTINGS_MANAGE).
	admin := permChecker.RequirePermissions("SYSTEM_SETTINGS_MANAGE")
	api.Get("/admin/coin-rewards", auth, admin, h.AdminListRewards)
	api.Post("/admin/coin-rewards", auth, admin, h.AdminCreateReward)
	api.Patch("/admin/coin-rewards/:id", auth, admin, h.AdminUpdateReward)
	api.Delete("/admin/coin-rewards/:id", auth, admin, h.AdminDeleteReward)
}
