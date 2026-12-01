package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

type UserPreferenceRepositoryInterface interface {
	GetByUserID(userID uuid.UUID) (*model.UserPreference, error)
	Upsert(pref *model.UserPreference) error
}

type UserPreferenceRepository struct {
	db *gorm.DB
}

func NewUserPreferenceRepository(db *gorm.DB) *UserPreferenceRepository {
	return &UserPreferenceRepository{db: db}
}

func (r *UserPreferenceRepository) GetByUserID(userID uuid.UUID) (*model.UserPreference, error) {
	var pref model.UserPreference
	err := r.db.Where("user_id = ?", userID).First(&pref).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &pref, nil
}

func (r *UserPreferenceRepository) Upsert(pref *model.UserPreference) error {
	return r.db.Save(pref).Error
}

// LeaderboardDisplays: leaderboard_display của từng user trong userIDs (một truy vấn). User chưa có dòng cài đặt không có
// trong map (người gọi coi như "name", mặc định của cột).
func (r *UserPreferenceRepository) LeaderboardDisplays(ctx context.Context, userIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	out := make(map[uuid.UUID]string, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		UserID             uuid.UUID
		LeaderboardDisplay string
	}
	if err := r.db.WithContext(ctx).Model(&model.UserPreference{}).Select("user_id, leaderboard_display").
		Where("user_id IN ?", userIDs).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.UserID] = row.LeaderboardDisplay
	}
	return out, nil
}
