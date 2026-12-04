package service

import (
	"errors"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// maxDeviceTokenLength: token FCM thực tế dài khoảng 150-200 ký tự; chặn chuỗi quá dài để không ghi rác vào DB.
const maxDeviceTokenLength = 4096

var (
	ErrDeviceTokenRequired   = errors.New("device token is required")
	ErrDeviceTokenTooLong    = errors.New("device token is too long")
	ErrDevicePlatformInvalid = errors.New("device platform must be android, ios or web")
)

// DeviceTokenService đăng ký/huỷ registration token FCM của thiết bị người dùng (POST/DELETE /api/notifications/devices).
type DeviceTokenService struct {
	repo repository.DeviceTokenRepositoryInterface
}

func NewDeviceTokenService(repo repository.DeviceTokenRepositoryInterface) *DeviceTokenService {
	return &DeviceTokenService{repo: repo}
}

// Register ghi token cho userID (gọi mỗi lần app mở/đăng nhập và khi FCM đổi token). Gọi lại với cùng token chỉ cập
// nhật last_seen_at.
func (s *DeviceTokenService) Register(userID uuid.UUID, token, platform string) error {
	token = strings.TrimSpace(token)
	platform = strings.ToLower(strings.TrimSpace(platform))
	if token == "" {
		return ErrDeviceTokenRequired
	}
	if len(token) > maxDeviceTokenLength {
		return ErrDeviceTokenTooLong
	}
	if !model.IsValidDevicePlatform(platform) {
		return ErrDevicePlatformInvalid
	}
	return s.repo.Upsert(userID, token, platform)
}

// Unregister huỷ token của chính userID (gọi trước khi đăng xuất). Token không có thì coi như đã huỷ.
func (s *DeviceTokenService) Unregister(userID uuid.UUID, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return ErrDeviceTokenRequired
	}
	return s.repo.DeleteForUser(userID, token)
}
