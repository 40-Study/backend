package repository

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// MaxDeviceTokensPerUser: giữ tối đa chừng này token mới nhất mỗi người; token cũ hơn (máy đã bỏ, cài lại app...) bị xoá
// khi đăng ký token mới để không gửi push vô ích.
const MaxDeviceTokensPerUser = 10

type DeviceTokenRepositoryInterface interface {
	Upsert(userID uuid.UUID, token, platform string) error
	DeleteForUser(userID uuid.UUID, token string) error
	DeleteTokens(tokens []string) error
	TokensByUserIDs(userIDs []uuid.UUID) (map[uuid.UUID][]string, error)
}

type DeviceTokenRepository struct {
	db *gorm.DB
}

func NewDeviceTokenRepository(db *gorm.DB) *DeviceTokenRepository {
	return &DeviceTokenRepository{db: db}
}

// Upsert ghi token cho userID. Token đã có (kể cả của người khác trên cùng máy) thì chuyển sang userID và cập nhật
// last_seen_at. Sau đó cắt bớt token cũ của userID quá MaxDeviceTokensPerUser.
func (r *DeviceTokenRepository) Upsert(userID uuid.UUID, token, platform string) error {
	return r.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		if err := tx.Exec(`INSERT INTO device_tokens (user_id, token, platform, last_seen_at, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT (token) DO UPDATE SET user_id = EXCLUDED.user_id, platform = EXCLUDED.platform,
				last_seen_at = EXCLUDED.last_seen_at, updated_at = EXCLUDED.updated_at`,
			userID, token, platform, now, now, now).Error; err != nil {
			return err
		}
		return tx.Exec(`DELETE FROM device_tokens WHERE user_id = ? AND id NOT IN (
				SELECT id FROM device_tokens WHERE user_id = ? ORDER BY last_seen_at DESC LIMIT ?)`,
			userID, userID, MaxDeviceTokensPerUser).Error
	})
}

// DeleteForUser huỷ token của chính userID (đăng xuất, tắt thông báo trên máy). Token không có hoặc của người khác thì
// không làm gì, không báo lỗi.
func (r *DeviceTokenRepository) DeleteForUser(userID uuid.UUID, token string) error {
	return r.db.Where("user_id = ? AND token = ?", userID, token).Delete(&model.DeviceToken{}).Error
}

// DeleteTokens xoá các token FCM báo không còn hợp lệ.
func (r *DeviceTokenRepository) DeleteTokens(tokens []string) error {
	if len(tokens) == 0 {
		return nil
	}
	return r.db.Where("token IN ?", tokens).Delete(&model.DeviceToken{}).Error
}

// TokensByUserIDs trả token của từng người trong userIDs (người không có token thì không có trong map).
func (r *DeviceTokenRepository) TokensByUserIDs(userIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	if len(userIDs) == 0 {
		return out, nil
	}
	var rows []model.DeviceToken
	if err := r.db.Select("user_id", "token").Where("user_id IN ?", userIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.UserID] = append(out[row.UserID], row.Token)
	}
	return out, nil
}
