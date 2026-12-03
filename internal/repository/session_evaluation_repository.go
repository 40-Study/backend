package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type SessionEvaluationFilter struct {
	SourceType string
	Band       string
	Search     string
	Page       int
	PageSize   int
}

type SessionEvaluationStats struct {
	Total               int
	VideoCount          int
	LiveCount           int
	AvgOverallScore     *float64
	NeedsAttentionCount int
	UnreadCount         int
}

type SessionEvaluationRepository struct {
	db *gorm.DB
}

func NewSessionEvaluationRepository(db *gorm.DB) *SessionEvaluationRepository {
	return &SessionEvaluationRepository{db: db}
}

func (r *SessionEvaluationRepository) Upsert(ctx context.Context, eval *model.SessionEvaluation) error {
	return r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "source_type"}, {Name: "source_session_id"}, {Name: "student_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"session_title", "context_title", "session_started_at", "session_ended_at",
			"duration_seconds", "active_seconds", "overall_score", "focus_score",
			"engagement_score", "comprehension_score", "discipline_score",
			"performance_band", "risk_level", "focus_label", "score_delta",
			"metrics_json", "timeline_json", "ai_analysis_json",
			"evaluation_source", "ai_model", "updated_at",
		}),
	}).Create(eval).Error
}

func (r *SessionEvaluationRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.SessionEvaluation, error) {
	var e model.SessionEvaluation
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &e, err
}

func (r *SessionEvaluationRepository) GetBySource(ctx context.Context, sourceType string, sourceSessionID, studentID uuid.UUID) (*model.SessionEvaluation, error) {
	var e model.SessionEvaluation
	err := r.db.WithContext(ctx).
		Where("source_type = ? AND source_session_id = ? AND student_id = ?", sourceType, sourceSessionID, studentID).
		First(&e).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &e, err
}

func (r *SessionEvaluationRepository) MarkNotified(ctx context.Context, id uuid.UUID, parentCount int, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Where("id = ?", id).
		Updates(map[string]interface{}{
			"notified_parent_count": parentCount,
			"notified_at":           at,
		}).Error
}

// ClaimNotification đặt notified_at nếu chưa có; true khi chính lời gọi này giành được quyền gửi thông báo.
func (r *SessionEvaluationRepository) ClaimNotification(ctx context.Context, id uuid.UUID, at time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Where("id = ? AND notified_at IS NULL", id).
		Update("notified_at", at)
	return res.RowsAffected == 1, res.Error
}

// NotifiedForLessonSince: con đã có phiếu khác của cùng bài được gửi tới phụ huynh từ mốc since.
func (r *SessionEvaluationRepository) NotifiedForLessonSince(ctx context.Context, studentID, lessonID, excludeID uuid.UUID, since time.Time) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Where("student_id = ? AND lesson_id = ? AND id <> ? AND notified_parent_count > 0 AND notified_at >= ?", studentID, lessonID, excludeID, since).
		Count(&n).Error
	return n > 0, err
}

func (r *SessionEvaluationRepository) MarkParentViewed(ctx context.Context, id, parentID uuid.UUID, at time.Time) error {
	return r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Where("id = ? AND parent_viewed_at IS NULL", id).
		Updates(map[string]interface{}{
			"parent_viewed_at": at,
			"parent_viewed_by": parentID,
		}).Error
}

func (r *SessionEvaluationRepository) SaveParentNote(ctx context.Context, id, parentID uuid.UUID, note string, at time.Time) error {
	var noteVal interface{} = note
	if strings.TrimSpace(note) == "" {
		noteVal = nil
	}
	updates := map[string]interface{}{
		"parent_note":    noteVal,
		"parent_note_by": parentID,
		"parent_note_at": at,
	}
	return r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Where("id = ?", id).
		Updates(updates).Error
}

func (r *SessionEvaluationRepository) RecentAverageScore(ctx context.Context, studentID uuid.UUID, excludeID *uuid.UUID, limit int) (*float64, error) {
	if limit <= 0 {
		limit = 5
	}
	q := r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Select("overall_score").
		Where("student_id = ?", studentID)
	if excludeID != nil && *excludeID != uuid.Nil {
		q = q.Where("id <> ?", *excludeID)
	}
	var scores []int
	if err := q.Order("session_ended_at DESC, created_at DESC").Limit(limit).Pluck("overall_score", &scores).Error; err != nil {
		return nil, err
	}
	if len(scores) == 0 {
		return nil, nil
	}
	sum := 0
	for _, sc := range scores {
		sum += sc
	}
	avg := float64(sum) / float64(len(scores))
	return &avg, nil
}

func (r *SessionEvaluationRepository) ListByStudent(ctx context.Context, studentID uuid.UUID, f SessionEvaluationFilter) ([]model.SessionEvaluation, int64, SessionEvaluationStats, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	f.PageSize = utils.ClampPageSize(f.PageSize, 15, 50)

	var statsRow struct {
		Total               int
		VideoCount          int
		LiveCount           int
		AvgOverallScore     sql.NullFloat64
		NeedsAttentionCount int
		UnreadCount         int
	}
	if err := r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).
		Select(`COUNT(*) AS total,
			COUNT(*) FILTER (WHERE source_type = 'video') AS video_count,
			COUNT(*) FILTER (WHERE source_type = 'live') AS live_count,
			AVG(overall_score) AS avg_overall_score,
			COUNT(*) FILTER (WHERE performance_band = 'needs_attention' OR risk_level = 'high') AS needs_attention_count,
			COUNT(*) FILTER (WHERE parent_viewed_at IS NULL) AS unread_count`).
		Where("student_id = ?", studentID).
		Scan(&statsRow).Error; err != nil {
		return nil, 0, SessionEvaluationStats{}, err
	}

	stats := SessionEvaluationStats{
		Total:               statsRow.Total,
		VideoCount:          statsRow.VideoCount,
		LiveCount:           statsRow.LiveCount,
		NeedsAttentionCount: statsRow.NeedsAttentionCount,
		UnreadCount:         statsRow.UnreadCount,
	}
	if statsRow.AvgOverallScore.Valid {
		v := statsRow.AvgOverallScore.Float64
		stats.AvgOverallScore = &v
	}

	q := r.db.WithContext(ctx).Model(&model.SessionEvaluation{}).Where("student_id = ?", studentID)
	if f.SourceType == model.SessionEvalSourceVideo || f.SourceType == model.SessionEvalSourceLive {
		q = q.Where("source_type = ?", f.SourceType)
	}
	if f.Band != "" {
		q = q.Where("performance_band = ?", f.Band)
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		like := "%" + s + "%"
		q = q.Where("session_title ILIKE ? OR context_title ILIKE ?", like, like)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, stats, err
	}

	var items []model.SessionEvaluation
	offset := (f.Page - 1) * f.PageSize
	if err := q.Order("session_ended_at DESC, created_at DESC").Offset(offset).Limit(f.PageSize).Find(&items).Error; err != nil {
		return nil, 0, stats, err
	}

	return items, total, stats, nil
}
