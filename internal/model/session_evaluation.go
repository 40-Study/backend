package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Nguồn phiên học được đánh giá hiệu suất.
const (
	SessionEvalSourceVideo = "video"
	SessionEvalSourceLive  = "live"
)

// Phân loại mức hiệu suất tổng thể của một phiên học (thang 0..100).
const (
	PerformanceBandExcellent      = "excellent"       // >= 85
	PerformanceBandGood           = "good"            // 70..84
	PerformanceBandAverage        = "average"         // 55..69
	PerformanceBandNeedsAttention = "needs_attention" // < 55
)

// Nguồn sinh nội dung phân tích.
const (
	EvaluationSourceAILLM      = "ai_llm"
	EvaluationSourceRuleBased  = "rule_based_fallback"
)

// SessionEvaluation lưu kết quả đánh giá hiệu suất bằng AI cho từng phiên học video (learning_sessions)
// hoặc từng buổi học trực tuyến (livestream_sessions) của một học sinh, phục vụ cả phụ huynh lẫn học sinh.
type SessionEvaluation struct {
	ID              uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt       time.Time  `gorm:"index:idx_session_eval_student_created,priority:2" json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	StudentID       uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_session_eval_unique,priority:3;index:idx_session_eval_student_created,priority:1" json:"student_id"`
	SourceType      string     `gorm:"type:varchar(16);not null;uniqueIndex:idx_session_eval_unique,priority:1;check:source_type IN ('video','live')" json:"source_type"`
	SourceSessionID uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:idx_session_eval_unique,priority:2" json:"source_session_id"`
	LessonID        *uuid.UUID `gorm:"type:uuid;index" json:"lesson_id,omitempty"`
	CourseID        *uuid.UUID `gorm:"type:uuid;index" json:"course_id,omitempty"`
	ClassID         *uuid.UUID `gorm:"type:uuid;index" json:"class_id,omitempty"`

	SessionTitle string `gorm:"type:varchar(255);not null" json:"session_title"`
	ContextTitle string `gorm:"type:varchar(255);not null;default:''" json:"context_title"`

	SessionStartedAt time.Time `gorm:"not null" json:"session_started_at"`
	SessionEndedAt   time.Time `gorm:"not null" json:"session_ended_at"`
	DurationSeconds  int       `gorm:"not null;default:0" json:"duration_seconds"`
	ActiveSeconds    int       `gorm:"not null;default:0" json:"active_seconds"`

	// Điểm đánh giá đa chiều (0..100). Các chỉ số phụ có thể nil nếu buổi học không phát sinh dữ liệu tương ứng.
	OverallScore       int      `gorm:"not null;check:overall_score BETWEEN 0 AND 100" json:"overall_score"`
	FocusScore         *int     `gorm:"check:focus_score IS NULL OR (focus_score BETWEEN 0 AND 100)" json:"focus_score"`
	EngagementScore    *int     `gorm:"check:engagement_score IS NULL OR (engagement_score BETWEEN 0 AND 100)" json:"engagement_score"`
	ComprehensionScore *int     `gorm:"check:comprehension_score IS NULL OR (comprehension_score BETWEEN 0 AND 100)" json:"comprehension_score"`
	DisciplineScore    *int     `gorm:"check:discipline_score IS NULL OR (discipline_score BETWEEN 0 AND 100)" json:"discipline_score"`
	PerformanceBand    string   `gorm:"type:varchar(24);not null;check:performance_band IN ('excellent','good','average','needs_attention')" json:"performance_band"`
	RiskLevel          string   `gorm:"type:varchar(16);not null;check:risk_level IN ('low','medium','high')" json:"risk_level"`
	FocusLabel         *string  `gorm:"type:varchar(32)" json:"focus_label,omitempty"`
	ScoreDelta         *float64 `json:"score_delta,omitempty"`

	// Dữ liệu chi tiết dạng JSONB để UI vẽ biểu đồ, mốc thời gian và đọc nhận xét sư phạm của AI.
	MetricsJSON    datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'" json:"metrics"`
	TimelineJSON   datatypes.JSON `gorm:"type:jsonb;not null;default:'[]'" json:"timeline"`
	AIAnalysisJSON datatypes.JSON `gorm:"type:jsonb;not null;default:'{}'" json:"ai_analysis"`

	EvaluationSource string `gorm:"type:varchar(32);not null;default:'rule_based_fallback'" json:"evaluation_source"`
	AIModel          string `gorm:"type:varchar(100);not null;default:''" json:"ai_model"`

	// Trạng thái gửi & phản hồi từ phụ huynh.
	NotifiedParentCount int        `gorm:"not null;default:0" json:"notified_parent_count"`
	NotifiedAt          *time.Time `json:"notified_at,omitempty"`
	ParentViewedAt      *time.Time `json:"parent_viewed_at,omitempty"`
	ParentViewedBy      *uuid.UUID `gorm:"type:uuid" json:"parent_viewed_by,omitempty"`
	ParentNote          *string    `gorm:"type:text" json:"parent_note,omitempty"`
	ParentNoteBy        *uuid.UUID `gorm:"type:uuid" json:"parent_note_by,omitempty"`
	ParentNoteAt        *time.Time `json:"parent_note_at,omitempty"`

	Student User `gorm:"foreignKey:StudentID;constraint:OnDelete:CASCADE" json:"-"`
}

func (SessionEvaluation) TableName() string { return "session_evaluations" }
