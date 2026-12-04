package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// AIChatTurnKeep: số lượt tối đa giữ lại cho mỗi (user, phiên); lượt cũ hơn bị xoá khi ghi lượt mới.
const AIChatTurnKeep = 40

// AIChatSessionKeep: số phiên tối đa giữ lại cho mỗi user; phiên có lượt cũ nhất bị xoá khi user mở phiên thứ AIChatSessionKeep+1.
const AIChatSessionKeep = 50

type AIChatTurnRepositoryInterface interface {
	// Recent trả tối đa limit lượt gần nhất của phiên, cũ -> mới. Luôn lọc theo user_id của người gọi.
	Recent(ctx context.Context, userID uuid.UUID, sessionID string, limit int) ([]model.AIChatTurn, error)
	// AppendExchange ghi câu hỏi + câu trả lời của một lượt (cùng giao dịch) rồi cắt phiên còn AIChatTurnKeep lượt.
	AppendExchange(ctx context.Context, userID uuid.UUID, sessionID, question, answer string) error
	// DeleteByUser xoá toàn bộ lịch sử chat AI của một user (xoá tài khoản).
	DeleteByUser(ctx context.Context, userID uuid.UUID) error
}

type AIChatTurnRepository struct {
	db *gorm.DB
}

func NewAIChatTurnRepository(db *gorm.DB) *AIChatTurnRepository {
	return &AIChatTurnRepository{db: db}
}

func (r *AIChatTurnRepository) Recent(ctx context.Context, userID uuid.UUID, sessionID string, limit int) ([]model.AIChatTurn, error) {
	var rows []model.AIChatTurn
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND session_id = ?", userID, sessionID).
		Order("id DESC").Limit(limit).Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, nil
}

func (r *AIChatTurnRepository) AppendExchange(ctx context.Context, userID uuid.UUID, sessionID, question, answer string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		rows := []model.AIChatTurn{
			{UserID: userID, SessionID: sessionID, Role: model.AIChatRoleUser, Content: question},
			{UserID: userID, SessionID: sessionID, Role: model.AIChatRoleAssistant, Content: answer},
		}
		if err := tx.Create(&rows).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			`DELETE FROM ai_chat_turns WHERE user_id = ? AND session_id = ? AND id NOT IN (
				SELECT id FROM ai_chat_turns WHERE user_id = ? AND session_id = ? ORDER BY id DESC LIMIT ?)`,
			userID, sessionID, userID, sessionID, AIChatTurnKeep).Error; err != nil {
			return err
		}
		// Giữ AIChatSessionKeep phiên gần nhất (theo lượt mới nhất) của user: số phiên không tăng vô hạn.
		return tx.Exec(
			`DELETE FROM ai_chat_turns WHERE user_id = ? AND session_id NOT IN (
				SELECT session_id FROM ai_chat_turns WHERE user_id = ? GROUP BY session_id ORDER BY MAX(id) DESC LIMIT ?)`,
			userID, userID, AIChatSessionKeep).Error
	})
}

func (r *AIChatTurnRepository) DeleteByUser(ctx context.Context, userID uuid.UUID) error {
	return r.db.WithContext(ctx).Where("user_id = ?", userID).Delete(&model.AIChatTurn{}).Error
}
