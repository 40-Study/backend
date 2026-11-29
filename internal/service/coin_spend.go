package service

import (
	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// ErrInsufficientCoins -> 409 INSUFFICIENT_COINS (contract C3).
var ErrInsufficientCoins = apperr.ConflictCode("INSUFFICIENT_COINS", "Bạn không đủ xu để thực hiện giao dịch này.")

// spendCoinsTx (lane BE-LIVE-GAME, C3): trừ amount xu của user TRONG transaction tx đang chạy và ghi một dòng ledger,
// trả số dư sau trừ. Khoá ví FOR UPDATE qua lockOrCreateWalletTx (cùng cơ chế SendGift) nên hai lần tiêu song song
// không cùng thấy số dư cũ; thiếu xu -> ErrInsufficientCoins và caller rollback cả transaction.
func spendCoinsTx(tx *gorm.DB, userID uuid.UUID, amount int64, txType model.CoinTransactionType, refType string, refID *uuid.UUID, desc string) (int64, error) {
	wallet, err := lockOrCreateWalletTx(tx, userID)
	if err != nil {
		return 0, err
	}
	if wallet.Balance < amount {
		return 0, ErrInsufficientCoins
	}
	balance := wallet.Balance - amount
	if err := tx.Model(&model.UserCoinWallet{}).Where("id = ?", wallet.ID).Updates(map[string]interface{}{
		"balance":     gorm.Expr("balance - ?", amount),
		"total_spent": gorm.Expr("total_spent + ?", amount),
	}).Error; err != nil {
		return 0, err
	}
	ledger := &model.CoinTransaction{
		WalletID:      wallet.ID,
		UserID:        userID,
		Type:          txType,
		Amount:        -amount,
		BalanceAfter:  balance,
		ReferenceType: strPtr(refType),
		ReferenceID:   refID,
		Description:   &desc,
	}
	if err := tx.Create(ledger).Error; err != nil {
		return 0, err
	}
	return balance, nil
}
