package model

import "github.com/google/uuid"

// CoinTxSpendRewardRedeem (C3): trừ xu khi đổi một phần thưởng (voucher) trong cửa hàng xu.
const CoinTxSpendRewardRedeem CoinTransactionType = "SPEND_REWARD_REDEEM"

// UserVoucherSourceCoinRedeem: user_vouchers.source của voucher nhận được khi đổi xu.
const UserVoucherSourceCoinRedeem = "coin_redeem"

// CoinReward (lane BE-LIVE-GAME, C3): một món trong cửa hàng đổi xu, trỏ tới voucher có sẵn. Đổi = trừ CoinCost xu +
// giảm Stock (nil = không giới hạn) + cấp user_vouchers theo VoucherService.GrantVoucherTx, trong MỘT transaction.
type CoinReward struct {
	BaseModel
	VoucherID   uuid.UUID `gorm:"type:uuid;not null;index" json:"voucher_id"`
	Title       string    `gorm:"type:varchar(255);not null" json:"title"`
	Description string    `gorm:"type:text;not null;default:''" json:"description"`
	CoinCost    int64     `gorm:"not null;check:chk_coin_reward_cost_pos,coin_cost > 0" json:"coin_cost"`
	// Stock nil = không giới hạn; CHECK >= 0 là lưới an toàn cuối nếu một nhánh trừ kho quên khoá dòng.
	Stock    *int `gorm:"check:chk_coin_reward_stock_nonneg,stock >= 0" json:"stock"`
	IsActive bool `gorm:"not null;default:true" json:"is_active"`

	Voucher *Voucher `gorm:"foreignKey:VoucherID;constraint:OnDelete:RESTRICT" json:"-"`
}

func (CoinReward) TableName() string {
	return "coin_rewards"
}
