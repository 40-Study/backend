package app

import (
	"log"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLiveGameRoutes (lane BE-LIVE-GAME, contract C3): ghi hình live bằng LiveKit Egress, chuỗi ngày học + freeze,
// đổi xu lấy voucher. Tự dựng service/handler ở đây (cùng lý do registerLessonAttachmentRoutes) để không sửa
// Repositories/Services/Handlers mà các lane khác đang đụng.
func registerLiveGameRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker) {
	egress, err := service.NewEgressClient(res.Config)
	if err != nil {
		// Không chặn khởi động: chỉ ghi hình trả 503 RECORDING_UNAVAILABLE.
		log.Printf("[RECORDING] Egress chưa cấu hình (%v): ghi hình buổi học sẽ trả 503 RECORDING_UNAVAILABLE. Xem API_DOCUMENTATION.md mục ghi hình.", err)
		egress = nil
	}
	recordings := service.NewLivestreamRecordingService(
		services.Livestream,
		repository.NewLivestreamRecordingRepository(res.DB),
		egress,
		res.MinioWrapper,
		res.Config.MinIOBucketName, // bucket private (EnsureBuckets): file chỉ ra ngoài qua presigned
	)
	services.Livestream.SetRecordingActiveSource(recordings.IsActive)
	services.Livestream.SetParentRecordingViewer(repository.NewParentChildReadRepository(res.DB))

	streaks := service.NewStreakService(res.DB, res.Config.StreakFreezePriceCoins).
		WithMilestoneNotifier(newParentActivityNotifier(res, services)) // lane BE-TRACK: báo PH mốc chuỗi (child_achievement)
	services.Enrollment.SetLessonCompletedHook(streaks.OnLessonCompleted)

	rewards := service.NewCoinRewardService(res.DB, services.Voucher)
	h := handler.NewLiveGameHandler(recordings, streaks, rewards, permChecker)
	router.SetupLiveGameRoutes(fiberApp.Group("/api"), res.Config, h, res.Redis, permChecker)
}
