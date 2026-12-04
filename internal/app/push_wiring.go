package app

import (
	"context"
	"errors"
	"log"
	"time"

	"gorm.io/gorm"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/push"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/socket"
)

// pushCloseWait: thời gian chờ các push đã xếp hàng gửi xong khi máy chủ dừng.
const pushCloseWait = 5 * time.Second

// wirePush bật push thiết bị (FCM) nếu có service account, và luôn mở API đăng ký token thiết bị (để app mobile đăng ký
// được trước khi server có khoá Firebase). Trả hàm dừng hàng đợi push, không bao giờ nil.
//
// Không có FIREBASE_CREDENTIALS_FILE/JSON: không gửi push, thông báo vẫn đi in-app + WebSocket như cũ. Có cấu hình
// nhưng khởi tạo lỗi (file sai, JSON hỏng): chỉ cảnh báo, không chặn khởi động.
func wirePush(cfg *config.Config, db *gorm.DB, notifier *socket.Notifier, h *handler.NotificationHandler) func() {
	tokens := repository.NewDeviceTokenRepository(db)
	h.SetDeviceTokens(service.NewDeviceTokenService(tokens))

	sender, err := push.NewFCMSender(context.Background(), cfg.FirebaseCredentialsFile, cfg.FirebaseCredentialsJSON)
	if err != nil {
		if errors.Is(err, push.ErrNoCredentials) {
			log.Printf("[push] chưa cấu hình Firebase: tắt push thiết bị (thông báo vẫn đi in-app + WebSocket)")
		} else {
			log.Printf("Warning: không bật được push FCM: %v", err)
		}
		return func() {}
	}
	svc := push.NewService(tokens, sender)
	notifier.SetPushSender(svc)
	log.Printf("[push] đã bật push thiết bị qua FCM")
	return func() { svc.Close(pushCloseWait) }
}
