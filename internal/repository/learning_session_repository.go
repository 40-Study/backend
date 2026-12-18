package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// LearningSessionRepository: lưu phiên học + sự kiện thô (contract C1, lane BE-TRACK).
type LearningSessionRepository struct {
	db *gorm.DB
}

func NewLearningSessionRepository(db *gorm.DB) *LearningSessionRepository {
	return &LearningSessionRepository{db: db}
}

// ErrLearningEventLimit: phiên đã đủ số sự kiện tối đa — service đổi sang lỗi nghiệp vụ.
var ErrLearningEventLimit = errors.New("learning session event limit reached")

// ErrLearningSessionEnded: phiên đã chốt trong lúc lô sự kiện đang ghi.
var ErrLearningSessionEnded = errors.New("learning session already ended")

func (r *LearningSessionRepository) Create(ctx context.Context, s *model.LearningSession) error {
	return r.db.WithContext(ctx).Create(s).Error
}

// GetByID trả nil khi không có.
func (r *LearningSessionRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.LearningSession, error) {
	var s model.LearningSession
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&s).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &s, err
}

// AppendEvents ghi một lô sự kiện trong MỘT transaction có khoá dòng phiên (FOR UPDATE): lô song song (heartbeat + beacon lúc
// đóng tab) không cùng vượt giới hạn, và lô tới sau khi end không lọt vào phiên đã chốt.
// endedGrace: lô tới sau end nhưng trong khoảng này vẫn được ghi và đánh cờ recompute_pending (xem model).
func (r *LearningSessionRepository) AppendEvents(ctx context.Context, sessionID uuid.UUID, events []model.LearningSessionEvent, maxEvents int, endedGrace time.Duration) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var s model.LearningSession
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", sessionID).First(&s).Error; err != nil {
			return err
		}
		lateAfterEnd := s.EndedAt != nil
		if lateAfterEnd && time.Since(*s.EndedAt) > endedGrace {
			return ErrLearningSessionEnded
		}
		if s.EventCount+len(events) > maxEvents {
			return ErrLearningEventLimit
		}
		if err := tx.CreateInBatches(events, 200).Error; err != nil {
			return err
		}
		updates := map[string]interface{}{"event_count": gorm.Expr("event_count + ?", len(events)), "last_event_at": time.Now()}
		if lateAfterEnd {
			updates["recompute_pending"] = true
		}
		return tx.Model(&model.LearningSession{}).Where("id = ?", sessionID).Updates(updates).Error
	})
}

// Refinalize ghi lại kết quả của phiên ĐÃ chốt có recompute_pending, giữ nguyên ended_at, rồi xoá cờ. Điều kiện
// recompute_pending = true trong WHERE: hai lần đọc song song chỉ một lần ghi.
func (r *LearningSessionRepository) Refinalize(ctx context.Context, s *model.LearningSession) error {
	return r.db.WithContext(ctx).Model(&model.LearningSession{}).Where("id = ? AND recompute_pending", s.ID).
		Updates(map[string]interface{}{"focus_score": s.FocusScore, "label": s.Label, "active_seconds": s.ActiveSeconds,
			"suggestions": s.Suggestions, "recompute_pending": false}).Error
}

// ClaimFocusAlert giành quyền báo phụ huynh cho phiên: chỉ MỘT lời gọi thấy focus_alerted_at còn NULL và ghi được (true),
// các lời gọi sau/song song nhận false — chốt lần đầu và Refinalize không báo trùng.
func (r *LearningSessionRepository) ClaimFocusAlert(ctx context.Context, sessionID uuid.UUID, at time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.LearningSession{}).Where("id = ? AND focus_alerted_at IS NULL", sessionID).
		Update("focus_alerted_at", at)
	return res.RowsAffected == 1, res.Error
}

// ListPendingRecompute: phiên đã chốt của user trong [from, to) còn lô sự kiện tới muộn chưa tính.
func (r *LearningSessionRepository) ListPendingRecompute(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.LearningSession, error) {
	var out []model.LearningSession
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND created_at >= ? AND created_at < ? AND ended_at IS NOT NULL AND recompute_pending", userID, from, to).
		Find(&out).Error
	return out, err
}

func (r *LearningSessionRepository) ListEvents(ctx context.Context, sessionID uuid.UUID) ([]model.LearningSessionEvent, error) {
	var events []model.LearningSessionEvent
	err := r.db.WithContext(ctx).Where("session_id = ?", sessionID).Order("at_ms ASC, id ASC").Find(&events).Error
	return events, err
}

// Finalize chốt phiên đúng MỘT lần: chỉ cập nhật khi ended_at còn NULL. Trả false khi phiên đã được chốt bởi request khác
// (hai lần end chạy song song) — caller đọc lại kết quả đã lưu thay vì ghi đè.
func (r *LearningSessionRepository) Finalize(ctx context.Context, s *model.LearningSession) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.LearningSession{}).Where("id = ? AND ended_at IS NULL", s.ID).
		Updates(map[string]interface{}{"ended_at": s.EndedAt, "focus_score": s.FocusScore, "label": s.Label,
			"active_seconds": s.ActiveSeconds, "suggestions": s.Suggestions})
	return res.RowsAffected == 1, res.Error
}

// ListStaleOpen: phiên của user mở trong [from, to) chưa end mà không có hoạt động từ trước `idleBefore` — tab đóng mà beacon
// end không tới. Series phụ huynh chốt hộ các phiên này để thời gian học không bị mất.
func (r *LearningSessionRepository) ListStaleOpen(ctx context.Context, userID uuid.UUID, from, to, idleBefore time.Time) ([]model.LearningSession, error) {
	var out []model.LearningSession
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND created_at >= ? AND created_at < ? AND ended_at IS NULL", userID, from, to).
		Where("COALESCE(last_event_at, created_at) < ?", idleBefore).
		Order("created_at ASC").Find(&out).Error
	return out, err
}

// ListEnded: phiên đã chốt của user bắt đầu trong [from, to).
func (r *LearningSessionRepository) ListEnded(ctx context.Context, userID uuid.UUID, from, to time.Time) ([]model.LearningSession, error) {
	var out []model.LearningSession
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND created_at >= ? AND created_at < ? AND ended_at IS NOT NULL", userID, from, to).
		Order("created_at ASC").Find(&out).Error
	return out, err
}

// LessonRewind: một lần tua lùi (to < from) trên một bài, gom từ MỌI phiên.
type LessonRewind struct {
	FromSeconds float64
	ToSeconds   float64
}

func (r *LearningSessionRepository) ListLessonRewinds(ctx context.Context, lessonID uuid.UUID, maxSpanSeconds float64) ([]LessonRewind, error) {
	var out []LessonRewind
	err := r.db.WithContext(ctx).Table("learning_session_events e").
		Select("e.from_seconds, e.to_seconds").
		Joins("JOIN learning_sessions s ON s.id = e.session_id").
		Where("s.lesson_id = ? AND e.event_type = ? AND e.to_seconds < e.from_seconds AND e.from_seconds - e.to_seconds <= ?",
			lessonID, model.LearningEventSeek, maxSpanSeconds).
		Scan(&out).Error
	return out, err
}

// MaxLessonPosition: vị trí xa nhất từng ghi nhận trên bài — độ dài dự phòng khi bài không có video đo được độ dài.
func (r *LearningSessionRepository) MaxLessonPosition(ctx context.Context, lessonID uuid.UUID) (float64, error) {
	var row struct{ V sql.NullFloat64 }
	err := r.db.WithContext(ctx).Table("learning_session_events e").
		Select("MAX(GREATEST(COALESCE(e.position_seconds, 0), COALESCE(e.from_seconds, 0), COALESCE(e.to_seconds, 0))) AS v").
		Joins("JOIN learning_sessions s ON s.id = e.session_id").
		Where("s.lesson_id = ?", lessonID).Scan(&row).Error
	return row.V.Float64, err
}

// LastStudyActivityAt: lần cuối con có hoạt động học (mở phiên, xem bài, nộp bài, làm quiz). nil = chưa từng.
func (r *LearningSessionRepository) LastStudyActivityAt(ctx context.Context, userID uuid.UUID) (*time.Time, error) {
	var row struct{ V sql.NullTime }
	err := r.db.WithContext(ctx).Raw(`SELECT GREATEST(
		(SELECT MAX(created_at) FROM learning_sessions WHERE user_id = @u),
		-- updated_at thay vì last_accessed_at: cột sau chỉ có default lúc tạo, mọi lần ghi tiến độ đều chạm updated_at.
		(SELECT MAX(updated_at) FROM lesson_progress WHERE user_id = @u AND deleted_at IS NULL),
		(SELECT MAX(created_at) FROM submissions WHERE user_id = @u),
		(SELECT MAX(started_at) FROM quiz_attempts WHERE user_id = @u)) AS v`, map[string]interface{}{"u": userID}).Scan(&row).Error
	if err != nil || !row.V.Valid {
		return nil, err
	}
	return &row.V.Time, nil
}

// EarliestSessionStart: lúc tạo phiên sớm nhất (giờ server) của user trên bài trong [since, until]; nil = không có phiên.
// Dùng làm mốc "bắt đầu phát" cho giới hạn thời gian thực của played_ranges (service.PlaybackStartSource).
func (r *LearningSessionRepository) EarliestSessionStart(ctx context.Context, userID, lessonID uuid.UUID, since, until time.Time) (*time.Time, error) {
	var row struct{ V sql.NullTime }
	err := r.db.WithContext(ctx).Model(&model.LearningSession{}).Select("MIN(created_at) AS v").
		Where("user_id = ? AND lesson_id = ? AND created_at >= ? AND created_at <= ?", userID, lessonID, since, until).
		Scan(&row).Error
	if err != nil || !row.V.Valid {
		return nil, err
	}
	return &row.V.Time, nil
}
