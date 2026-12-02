package app

import (
	"context"
	"io"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerLiveGameRoutes (lane BE-LIVE-GAME, contract C3): ghi hình live bằng LiveKit Egress, chuỗi ngày học + freeze,
// đổi xu lấy voucher. Tự dựng service/handler ở đây (cùng lý do registerLessonAttachmentRoutes) để không sửa
// Repositories/Services/Handlers mà các lane khác đang đụng.
//
// backgroundCtx huỷ khi máy chủ dừng; hàm trả về chờ các việc nền (sao bản ghi) ghi xong kết quả.
func registerLiveGameRoutes(fiberApp *fiber.App, res *Resources, services *Services, permChecker *middleware.PermissionChecker, backgroundCtx context.Context) (waitBackground func(time.Duration)) {
	egress, err := service.NewEgressClient(res.Config)
	if err != nil {
		// Không chặn khởi động: chỉ ghi hình trả 503 RECORDING_UNAVAILABLE.
		log.Printf("[RECORDING] Egress chưa cấu hình (%v): ghi hình buổi học sẽ trả 503 RECORDING_UNAVAILABLE. Xem API_DOCUMENTATION.md mục ghi hình.", err)
		egress = nil
	}
	recordingRepo := repository.NewLivestreamRecordingRepository(res.DB)
	recordings := service.NewLivestreamRecordingService(
		services.Livestream,
		recordingRepo,
		egress,
		res.MinioWrapper,
		res.Config.MinIOBucketName, // bucket private (EnsureBuckets): file chỉ ra ngoài qua presigned
	)
	services.Livestream.SetRecordingActiveSource(recordings.IsActive)
	// Job đóng phòng buổi học hết giờ dừng luôn bản ghi đang chạy (không có người gọi, xem EndAsSystem).
	services.Livestream.SetRecordingStopper(func(ctx context.Context, sessionID uuid.UUID) error {
		_, err := recordings.StopAsSystem(ctx, sessionID)
		return err
	})
	var uploader interface {
		PutStream(ctx context.Context, bucket, objectKey string, reader io.Reader, size int64, contentType string) error
		CleanupObject(ctx context.Context, bucket, objectKey string) error
	}
	if res.MinioWrapper != nil {
		uploader = res.MinioWrapper // MinIO không cấu hình thì vẫn thêm link được, chỉ nút sao về MinIO trả 503
	}
	recordings.EnableExternal(backgroundCtx, recordingRepo, uploader, service.RecordingExternalOptions{
		Hosts: res.Config.RecordingExternalHosts, MaxBytes: res.Config.RecordingImportMaxBytes,
		Concurrency: res.Config.RecordingImportConcurrency, MaxPerSession: res.Config.RecordingExternalMaxPerSession,
	})
	services.Livestream.SetParentRecordingViewer(repository.NewParentChildReadRepository(res.DB))

	streaks := service.NewStreakService(res.DB, res.Config.StreakFreezePriceCoins).
		WithMilestoneNotifier(newParentActivityNotifier(res, services)) // lane BE-TRACK: báo PH mốc chuỗi (child_achievement)
	services.Enrollment.SetLessonCompletedHook(streaks.OnLessonCompleted)

	rewards := service.NewCoinRewardService(res.DB, services.Voucher)
	h := handler.NewLiveGameHandler(recordings, streaks, rewards, permChecker)
	router.SetupLiveGameRoutes(fiberApp.Group("/api"), res.Config, h, res.Redis, permChecker)
	return recordings.WaitImports
}
