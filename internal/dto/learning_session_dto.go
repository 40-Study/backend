package dto

import (
	"time"

	"github.com/google/uuid"
)

// Contract C1 (plans/261129-1800-web-gap-fill/contracts.md) — shape là SSOT, không tự đổi.

type CreateLearningSessionDTO struct {
	LessonID        string    `json:"lesson_id" validate:"required,uuid"`
	ClientStartedAt time.Time `json:"client_started_at" validate:"required"`
}

type CreateLearningSessionResponseDTO struct {
	SessionID uuid.UUID `json:"session_id"`
}

// LearningEventDTO: một sự kiện thô; field số là con trỏ để phân biệt "không gửi" với 0.
type LearningEventDTO struct {
	Type            string   `json:"type"`
	AtMs            *int64   `json:"at_ms"`
	PositionSeconds *float64 `json:"position_seconds,omitempty"`
	FromSeconds     *float64 `json:"from_seconds,omitempty"`
	ToSeconds       *float64 `json:"to_seconds,omitempty"`
	Rate            *float64 `json:"rate,omitempty"`
}

type LearningEventsDTO struct {
	Events []LearningEventDTO `json:"events"`
}

type LearningSuggestionDTO struct {
	Type        string   `json:"type"` // take_break | rewatch
	FromSeconds *float64 `json:"from_seconds,omitempty"`
	ToSeconds   *float64 `json:"to_seconds,omitempty"`
	Text        string   `json:"text"`
}

type LearningSessionResultDTO struct {
	SessionID     uuid.UUID               `json:"session_id"`
	FocusScore    *int                    `json:"focus_score"`
	Label         *string                 `json:"label"`
	ActiveSeconds int                     `json:"active_seconds"`
	Suggestions   []LearningSuggestionDTO `json:"suggestions"`
	Source        string                  `json:"source"`
}

// ===== Phụ huynh =====

type ChildFocusPointDTO struct {
	BucketStart  string   `json:"bucket_start"` // YYYY-MM-DD theo giờ Việt Nam
	FocusScore   *float64 `json:"focus_score"`
	StudyMinutes int      `json:"study_minutes"`
}

type ChildFocusSeriesDTO struct {
	Period string               `json:"period"`
	Series []ChildFocusPointDTO `json:"series"`
}

// ReportMetricDTO: value là số (phần trăm / điểm) hoặc null khi thiếu dữ liệu hay thiếu quyền xem.
type ReportMetricDTO struct {
	Value *float64 `json:"value"`
	Text  string   `json:"text"`
}

type ChildAIReportDTO struct {
	Summary        string          `json:"summary"`
	Attendance     ReportMetricDTO `json:"attendance"`
	Attitude       ReportMetricDTO `json:"attitude"`
	Focus          ReportMetricDTO `json:"focus"`
	ProgressVsGoal ReportMetricDTO `json:"progress_vs_goal"`
	RiskLevel      string          `json:"risk_level"` // low | medium | high
	GeneratedAt    time.Time       `json:"generated_at"`
	Source         string          `json:"source"`
}

// ===== Giảng viên =====

type RewindBucketDTO struct {
	FromSeconds int `json:"from_seconds"`
	ToSeconds   int `json:"to_seconds"`
	RewindCount int `json:"rewind_count"`
}

type RewindHeatmapDTO struct {
	LessonID        uuid.UUID         `json:"lesson_id"`
	DurationSeconds int               `json:"duration_seconds"`
	Buckets         []RewindBucketDTO `json:"buckets"`
}

type QuestionStatDTO struct {
	QuestionID          uuid.UUID `json:"question_id"`
	Content             string    `json:"content"`
	Attempts            int       `json:"attempts"`
	WrongRate           float64   `json:"wrong_rate"`
	FirstTryCorrectRate float64   `json:"first_try_correct_rate"`
	AvgThinkSeconds     *float64  `json:"avg_think_seconds"`
}

type QuestionStatsDTO struct {
	Items []QuestionStatDTO `json:"items"`
}
