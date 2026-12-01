package app

import (
	"context"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"study.com/v1/internal/handler"
	asynq_queue "study.com/v1/internal/queue/asynq"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/router"
	"study.com/v1/internal/service"
)

// registerMessageAttachmentRoutes: tệp đính kèm tin nhắn. Tự dựng repo/service ở đây (cùng lý do
// registerLessonAttachmentRoutes), nối vào ConversationService và đăng ký job dọn tệp tải lên mà không gửi.
// Tệp nằm ở MINIO_BUCKET_NAME (luôn private, xem EnsureBuckets), chỉ ra ngoài qua presigned URL ngắn hạn.
func registerMessageAttachmentRoutes(fiberApp *fiber.App, res *Resources, services *Services) {
	svc := service.NewMessageAttachmentService(repository.NewMessageUploadRepository(res.DB), res.MinioWrapper, res.Config.MinIOBucketName)
	services.Conversation.SetMessageAttachments(svc)
	router.SetupMessageAttachmentRoutes(fiberApp.Group("/api"), res.Config, handler.NewMessageAttachmentHandler(svc), res.Redis)

	// Mỗi giờ, queue "low". Nhiều instance cùng chạy vẫn an toàn: xoá dòng dùng SKIP LOCKED và xoá object là idempotent.
	if res.Queue != nil {
		if err := res.Queue.Schedule("message_upload_cleanup", asynq_queue.EveryInterval(time.Hour), func(ctx context.Context, _ []byte) error {
			n, err := svc.CleanupStale(ctx)
			if n > 0 {
				log.Printf("[attachments] đã dọn %d tệp đính kèm tin nhắn không được gửi", n)
			}
			return err
		}, "low"); err != nil {
			log.Printf("Warning: register message upload cleanup job: %v", err)
		}
	}
}
