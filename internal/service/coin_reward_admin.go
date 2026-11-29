package service

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// ensureVoucherExists: phần thưởng phải trỏ tới voucher có thật (chưa xoá mềm).
func (s *CoinRewardService) ensureVoucherExists(ctx context.Context, voucherID uuid.UUID) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(&model.Voucher{}).Where("id = ?", voucherID).Count(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return ErrRewardVoucherMissing
	}
	return nil
}

func (s *CoinRewardService) Create(ctx context.Context, req dto.CreateCoinRewardRequest) (*dto.CoinRewardResponse, error) {
	voucherID, err := uuid.Parse(req.VoucherID)
	if err != nil {
		return nil, ErrRewardVoucherMissing
	}
	if err := s.ensureVoucherExists(ctx, voucherID); err != nil {
		return nil, err
	}
	r := model.CoinReward{
		VoucherID:   voucherID,
		Title:       strings.TrimSpace(req.Title),
		Description: strings.TrimSpace(req.Description),
		CoinCost:    req.CoinCost,
		Stock:       req.Stock,
		IsActive:    true,
	}
	if err := s.db.WithContext(ctx).Omit("Voucher").Create(&r).Error; err != nil {
		return nil, err
	}
	resp := toCoinRewardResponse(&r)
	return &resp, nil
}

func (s *CoinRewardService) Update(ctx context.Context, id uuid.UUID, req dto.UpdateCoinRewardRequest) (*dto.CoinRewardResponse, error) {
	var r model.CoinReward
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrCoinRewardNotFound
	}
	if err != nil {
		return nil, err
	}
	updates := map[string]interface{}{}
	if req.Title != nil {
		updates["title"] = strings.TrimSpace(*req.Title)
	}
	if req.Description != nil {
		updates["description"] = strings.TrimSpace(*req.Description)
	}
	if req.CoinCost != nil {
		updates["coin_cost"] = *req.CoinCost
	}
	if req.ClearStock {
		updates["stock"] = nil
	} else if req.Stock != nil {
		updates["stock"] = *req.Stock
	}
	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
	}
	if len(updates) > 0 {
		if err := s.db.WithContext(ctx).Model(&model.CoinReward{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return nil, err
		}
		if err := s.db.WithContext(ctx).Where("id = ?", id).Take(&r).Error; err != nil {
			return nil, err
		}
	}
	resp := toCoinRewardResponse(&r)
	return &resp, nil
}

// Delete xoá mềm (BaseModel): lịch sử ledger vẫn trỏ được tới reference_id cũ.
func (s *CoinRewardService) Delete(ctx context.Context, id uuid.UUID) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&model.CoinReward{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrCoinRewardNotFound
	}
	return nil
}
