package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// LiveAttentionRow: mức tập trung gộp của một học viên trong một buổi live (từ các bin 30 giây đã lưu).
type LiveAttentionRow struct {
	UserID         uuid.UUID
	UserName       string
	Bins           int
	AvgFocusScore  float64
	DriftingBins   int
	DistractedBins int
	CameraOnBins   int
}

// LiveAttentionRepositoryInterface: đọc bin chú ý của buổi live (bảng session_attention_bins, scope_type = 'live').
type LiveAttentionRepositoryInterface interface {
	// StudentAggregates gộp theo học viên của phòng (role student), người tập trung thấp nhất đứng trước; tối đa limit người.
	StudentAggregates(ctx context.Context, sessionID uuid.UUID, limit int) ([]LiveAttentionRow, error)
}

type LiveAttentionRepository struct{ db *gorm.DB }

func NewLiveAttentionRepository(db *gorm.DB) *LiveAttentionRepository {
	return &LiveAttentionRepository{db: db}
}

func (r *LiveAttentionRepository) StudentAggregates(ctx context.Context, sessionID uuid.UUID, limit int) ([]LiveAttentionRow, error) {
	rows := []LiveAttentionRow{}
	err := r.db.WithContext(ctx).Table("session_attention_bins AS b").
		Select(`b.user_id AS user_id,
			COALESCE(NULLIF(TRIM(u.full_name), ''), u.user_name) AS user_name,
			COUNT(*) AS bins,
			AVG(b.focus_score) AS avg_focus_score,
			COUNT(*) FILTER (WHERE b.state = 'drifting') AS drifting_bins,
			COUNT(*) FILTER (WHERE b.state = 'distracted') AS distracted_bins,
			COUNT(*) FILTER (WHERE b.camera_mode = 'on') AS camera_on_bins`).
		Joins("JOIN users u ON u.id = b.user_id").
		Where("b.scope_type = ? AND b.scope_id = ?", model.StudyScopeLive, sessionID).
		Where("EXISTS (SELECT 1 FROM participants p WHERE p.session_id = b.scope_id AND p.user_id = b.user_id AND p.role = ? AND p.deleted_at IS NULL)", model.ParticipantRoleStudent).
		Group("b.user_id, u.full_name, u.user_name").
		Order("avg_focus_score ASC, user_name ASC").
		Limit(limit).
		Scan(&rows).Error
	return rows, err
}
