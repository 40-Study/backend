package dto

import (
	"time"

	"github.com/google/uuid"
)

// DTO của lane BE-LIVE-GAME (contract C3, plans/261129-1800-web-gap-fill/contracts.md). Shape là SSOT, không đổi tên.

// RecordingActionResponse: POST /api/livestream/:id/recording/start|stop.
type RecordingActionResponse struct {
	RecordingID uuid.UUID `json:"recording_id"`
	Status      string    `json:"status"`
}

// RecordingItemResponse: một dòng của GET /api/livestream/:id/recordings.
type RecordingItemResponse struct {
	ID              uuid.UUID  `json:"id"`
	Status          string     `json:"status"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	DurationSeconds *int       `json:"duration_seconds"`
	PlaybackURL     *string    `json:"playback_url"`
	// Source: "hosted" = file trên MinIO (playback_url ký sẵn 1 giờ), "external" = link ở nền tảng khác (playback_url
	// chính là link đó). ImportStatus: none|pending|done|failed (sao link ngoài về MinIO). Part: số phần GV nhập.
	Source       string `json:"source"`
	ImportStatus string `json:"import_status"`
	Part         *int   `json:"part"`
	// ImportError: lý do ngắn của lần sao thất bại; CHỈ có với người quản trị phiên, người khác không có trường này.
	ImportError *string `json:"import_error,omitempty"`
}

// AddExternalRecordingRequest: POST /api/livestream/:id/recordings/external.
type AddExternalRecordingRequest struct {
	URL             string `json:"url"`
	DurationSeconds *int   `json:"duration_seconds"`
	Part            *int   `json:"part"`
}

// RecordingImportResponse: POST /api/livestream/:id/recordings/:recId/import.
type RecordingImportResponse struct {
	RecordingID  uuid.UUID `json:"recording_id"`
	ImportStatus string    `json:"import_status"`
}

// StreakMeResponse: GET /api/gamification/streak/me.
type StreakMeResponse struct {
	CurrentStreak    int   `json:"current_streak"`
	LongestStreak    int   `json:"longest_streak"`
	FreezeCount      int   `json:"freeze_count"`
	FreezePriceCoins int64 `json:"freeze_price_coins"`
}

// StreakFreezePurchaseResponse: POST /api/gamification/streak/freeze/purchase.
type StreakFreezePurchaseResponse struct {
	FreezeCount int   `json:"freeze_count"`
	CoinBalance int64 `json:"coin_balance"`
}

// CoinRewardResponse: một món của GET /api/coins/rewards (và kết quả admin CRUD).
type CoinRewardResponse struct {
	ID          uuid.UUID `json:"id"`
	VoucherID   uuid.UUID `json:"voucher_id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	CoinCost    int64     `json:"coin_cost"`
	Stock       *int      `json:"stock"`
	// IsActive: admin cần biết món nào đang tắt (GET /api/admin/coin-rewards trả cả món tắt). Danh sách công khai chỉ
	// có món đang bật nên ở đó luôn true, không lộ gì thêm; dùng chung DTO thay vì tách bản admin.
	IsActive bool `json:"is_active"`
}

// CoinRewardRedeemResponse: POST /api/coins/rewards/:id/redeem.
type CoinRewardRedeemResponse struct {
	UserVoucherID uuid.UUID `json:"user_voucher_id"`
	VoucherCode   string    `json:"voucher_code"`
	CoinBalance   int64     `json:"coin_balance"`
}

// CreateCoinRewardRequest: POST /api/admin/coin-rewards. stock bỏ trống/null = không giới hạn.
type CreateCoinRewardRequest struct {
	VoucherID   string `json:"voucher_id" validate:"required,uuid"`
	Title       string `json:"title" validate:"required,min=1,max=255"`
	Description string `json:"description" validate:"max=2000"`
	CoinCost    int64  `json:"coin_cost" validate:"required,gt=0,lte=100000000"`
	Stock       *int   `json:"stock" validate:"omitempty,gte=0"`
}

// UpdateCoinRewardRequest: PATCH /api/admin/coin-rewards/:id. Trường vắng = giữ nguyên. Gỡ giới hạn kho bằng
// clear_stock=true (stock null trong JSON không phân biệt được với "không gửi").
type UpdateCoinRewardRequest struct {
	Title       *string `json:"title" validate:"omitempty,min=1,max=255"`
	Description *string `json:"description" validate:"omitempty,max=2000"`
	CoinCost    *int64  `json:"coin_cost" validate:"omitempty,gt=0,lte=100000000"`
	Stock       *int    `json:"stock" validate:"omitempty,gte=0"`
	ClearStock  bool    `json:"clear_stock"`
	IsActive    *bool   `json:"is_active"`
}
