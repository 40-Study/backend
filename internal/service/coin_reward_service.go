package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

var (
	ErrCoinRewardNotFound = apperr.NotFound("Không tìm thấy phần thưởng.")
	ErrRewardOutOfStock   = apperr.ConflictCode("OUT_OF_STOCK", "Phần thưởng này đã hết.")
	// ErrRewardAlreadyOwned: ví đã có voucher này; đổi lần nữa chỉ mất xu vì GrantVoucherTx dùng lại dòng cũ.
	ErrRewardAlreadyOwned = apperr.ConflictCode("VOUCHER_ALREADY_OWNED", "Bạn đã có voucher này trong ví.")
	// ErrRewardUnavailable: voucher gốc đang tắt/hết hạn/hết lượt nên không cấp được.
	ErrRewardUnavailable    = apperr.ConflictCode("REWARD_UNAVAILABLE", "Phần thưởng tạm thời không đổi được.")
	ErrRewardVoucherMissing = apperr.BadRequestCode("ERR_VALIDATION", "Voucher không tồn tại.")
)

// voucherGranter: VoucherService.GrantVoucherTx — cấp user_vouchers trong transaction của người gọi, cùng luật kiểm
// voucher còn dùng được như phát giải cuộc thi.
type voucherGranter interface {
	GrantVoucherTx(ctx context.Context, tx *gorm.DB, userID, voucherID uuid.UUID, source, notes string) (*model.UserVoucher, error)
}

// CoinRewardService (lane BE-LIVE-GAME, C3): cửa hàng đổi xu lấy voucher.
type CoinRewardService struct {
	db       *gorm.DB
	vouchers voucherGranter
}

func NewCoinRewardService(db *gorm.DB, vouchers voucherGranter) *CoinRewardService {
	return &CoinRewardService{db: db, vouchers: vouchers}
}

func toCoinRewardResponse(r *model.CoinReward) dto.CoinRewardResponse {
	return dto.CoinRewardResponse{ID: r.ID, VoucherID: r.VoucherID, Title: r.Title, Description: r.Description, CoinCost: r.CoinCost, Stock: r.Stock, IsActive: r.IsActive}
}

// List: phần thưởng đang bật (gồm cả món stock = 0 để web hiện "hết hàng"), rẻ trước. activeOnly=false cho admin.
func (s *CoinRewardService) List(ctx context.Context, activeOnly bool) ([]dto.CoinRewardResponse, error) {
	q := s.db.WithContext(ctx).Order("coin_cost ASC, created_at ASC")
	if activeOnly {
		q = q.Where("is_active = ?", true)
	}
	var rows []model.CoinReward
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]dto.CoinRewardResponse, 0, len(rows))
	for i := range rows {
		out = append(out, toCoinRewardResponse(&rows[i]))
	}
	return out, nil
}

// Redeem đổi xu lấy voucher trong MỘT transaction: khoá dòng phần thưởng (FOR UPDATE) trước mọi kiểm tra, nên hai
// người cùng đổi món stock = 1 được xếp hàng — người sau thấy stock 0 và nhận OUT_OF_STOCK, không âm kho. Bất kỳ bước
// nào lỗi (thiếu xu, voucher hết hạn) thì rollback, không trừ xu cũng không giảm kho.
func (s *CoinRewardService) Redeem(ctx context.Context, userID, rewardID uuid.UUID) (*dto.CoinRewardRedeemResponse, error) {
	var out dto.CoinRewardRedeemResponse
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var reward model.CoinReward
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND is_active = ?", rewardID, true).Take(&reward).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCoinRewardNotFound
		}
		if err != nil {
			return err
		}
		if reward.Stock != nil && *reward.Stock <= 0 {
			return ErrRewardOutOfStock
		}
		// Khoá ví của user TRƯỚC khi kiểm "đã sở hữu": hai phần thưởng KHÁC nhau cùng trỏ một voucher không chung
		// dòng reward để khoá, nên nếu không tuần tự hoá theo user thì cả hai cùng thấy owned = 0 và trừ xu hai lần.
		// Thứ tự khoá reward -> ví thống nhất mọi nhánh đổi thưởng nên không deadlock.
		if _, err := lockOrCreateWalletTx(tx, userID); err != nil {
			return err
		}
		var owned int64
		if err := tx.Model(&model.UserVoucher{}).Where("user_id = ? AND voucher_id = ?", userID, reward.VoucherID).
			Count(&owned).Error; err != nil {
			return err
		}
		if owned > 0 {
			return ErrRewardAlreadyOwned
		}
		uv, err := s.vouchers.GrantVoucherTx(ctx, tx, userID, reward.VoucherID, model.UserVoucherSourceCoinRedeem,
			fmt.Sprintf("Đổi %d xu: %s", reward.CoinCost, reward.Title))
		if err != nil {
			var grantErr *VoucherGrantError
			if errors.As(err, &grantErr) {
				return ErrRewardUnavailable
			}
			return err
		}
		balance, err := spendCoinsTx(tx, userID, reward.CoinCost, model.CoinTxSpendRewardRedeem, "coin_reward", &reward.ID,
			fmt.Sprintf("Đổi phần thưởng: %s", reward.Title))
		if err != nil {
			return err
		}
		if reward.Stock != nil {
			if err := tx.Model(&model.CoinReward{}).Where("id = ?", reward.ID).
				Update("stock", gorm.Expr("stock - 1")).Error; err != nil {
				return err
			}
		}
		var code string
		if err := tx.Model(&model.Voucher{}).Where("id = ?", reward.VoucherID).Select("code").Scan(&code).Error; err != nil {
			return err
		}
		out = dto.CoinRewardRedeemResponse{UserVoucherID: uv.ID, VoucherCode: code, CoinBalance: balance}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}
