package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// PointAward: một lần cộng điểm thưởng tự động.
type PointAward struct {
	UserID      uuid.UUID
	Type        string // giá trị hợp lệ của CHECK point_transactions.type
	Points      int
	ReferenceID uuid.UUID
	Description string
	AwardKey    string // unique: cùng khoá thì chỉ cộng một lần
	// Đếm thêm vào bảng xếp hạng tuần/tháng (leaderboard_entries) ngoài cột points.
	LessonsCompleted int
	QuizzesCompleted int
	At               time.Time
}

// PointAwardRepository ghi điểm thưởng: user_points + point_transactions + leaderboard_entries tuần/tháng.
type PointAwardRepository struct {
	db *gorm.DB
}

func NewPointAwardRepository(db *gorm.DB) *PointAwardRepository {
	return &PointAwardRepository{db: db}
}

// AwardOnce cộng điểm đúng một lần cho mỗi AwardKey, trong một transaction. Khoá dòng user_points FOR UPDATE trước
// nên mọi lần cộng của cùng người dùng chạy tuần tự (số dư balance đúng, dòng bảng xếp hạng kỳ mới không bị tạo đôi).
// Khoá đã có (đã cộng trước đó, hoặc request song song vừa cộng) thì không đổi gì và trả false.
func (r *PointAwardRepository) AwardOnce(ctx context.Context, a PointAward) (bool, error) {
	awarded := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`INSERT INTO user_points (user_id, total_points, current_points, lifetime_points, level, level_progress, created_at, updated_at)
			VALUES (?, 0, 0, 0, 1, 0, ?, ?) ON CONFLICT (user_id) DO NOTHING`, a.UserID, a.At, a.At).Error; err != nil {
			return err
		}
		var total int
		if err := tx.Raw(`SELECT total_points FROM user_points WHERE user_id = ? FOR UPDATE`, a.UserID).Scan(&total).Error; err != nil {
			return err
		}
		res := tx.Exec(`INSERT INTO point_transactions (user_id, points, type, description, reference_id, balance, award_key, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (award_key) DO NOTHING`,
			a.UserID, a.Points, a.Type, a.Description, a.ReferenceID, total+a.Points, a.AwardKey, a.At)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if err := tx.Exec(`UPDATE user_points SET total_points = total_points + ?, current_points = current_points + ?,
			lifetime_points = lifetime_points + ?, updated_at = ? WHERE user_id = ?`,
			a.Points, a.Points, a.Points, a.At, a.UserID).Error; err != nil {
			return err
		}
		for _, p := range []struct{ typ, period string }{{"weekly", periodAt("weekly", a.At)}, {"monthly", periodAt("monthly", a.At)}} {
			if err := addLeaderboardEntry(tx, a, p.typ, p.period); err != nil {
				return err
			}
		}
		awarded = true
		return nil
	})
	return awarded, err
}

func addLeaderboardEntry(tx *gorm.DB, a PointAward, periodType, period string) error {
	res := tx.Exec(`UPDATE leaderboard_entries SET points = points + ?, lessons_completed = lessons_completed + ?,
		quizzes_completed = quizzes_completed + ? WHERE user_id = ? AND period_type = ? AND period = ?`,
		a.Points, a.LessonsCompleted, a.QuizzesCompleted, a.UserID, periodType, period)
	if res.Error != nil || res.RowsAffected > 0 {
		return res.Error
	}
	return tx.Exec(`INSERT INTO leaderboard_entries (user_id, period, period_type, points, rank, lessons_completed, quizzes_completed, study_minutes, created_at)
		VALUES (?, ?, ?, ?, 0, ?, ?, 0, ?)`, a.UserID, period, periodType, a.Points, a.LessonsCompleted, a.QuizzesCompleted, a.At).Error
}
