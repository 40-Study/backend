package dto

import (
	"time"

	"github.com/google/uuid"
)

type SessionRewindHotspotDTO struct {
	FromSeconds float64 `json:"from_seconds"`
	ToSeconds   float64 `json:"to_seconds"`
	Label       string  `json:"label"`
	RewindCount int     `json:"rewind_count"`
}

type SessionEvaluationMetricsDTO struct {
	// Chung
	ActiveRatioPct float64 `json:"active_ratio_pct"`
	// Video
	TabSwitches          int                       `json:"tab_switches"`
	AvgPlaybackRate      float64                   `json:"avg_playback_rate"`
	ForwardSeeks         int                       `json:"forward_seeks"`
	RewindCount          int                       `json:"rewind_count"`
	PauseCount           int                       `json:"pause_count"`
	IdleSeconds          int                       `json:"idle_seconds"`
	VideoDurationSeconds int                       `json:"video_duration_seconds"`
	VideoCoveragePct     *float64                  `json:"video_coverage_pct,omitempty"`
	LessonCompleted      bool                      `json:"lesson_completed"`
	RewindHotspots       []SessionRewindHotspotDTO `json:"rewind_hotspots,omitempty"`
	// Live
	JoinedLateMinutes  int      `json:"joined_late_minutes"`
	LeftEarlyMinutes   int      `json:"left_early_minutes"`
	PresenceRatioPct   *float64 `json:"presence_ratio_pct,omitempty"`
	ChatMessagesCount  int      `json:"chat_messages_count"`
	AttendanceStatus   string   `json:"attendance_status,omitempty"`
	TeacherName        string   `json:"teacher_name,omitempty"`
	// Study Assist AI formative quiz (dùng cho cả Video & Live nếu có)
	StudyAssistAnswered      int      `json:"study_assist_answered"`
	StudyAssistCorrect       int      `json:"study_assist_correct"`
	StudyAssistTimedOut      int      `json:"study_assist_timed_out"`
	StudyAssistComprehension *int     `json:"study_assist_comprehension,omitempty"`
	StudyAssistResponse      *int     `json:"study_assist_response,omitempty"`
	StudyAssistOnTabPct      *int     `json:"study_assist_on_tab_pct,omitempty"`
	StudyAssistSummary       []string `json:"study_assist_summary,omitempty"`
	// ComprehensionEvidence: "quiz" | "none" — điểm hiểu bài chỉ có khi học sinh đã trả lời câu hỏi kiểm tra.
	ComprehensionEvidence string `json:"comprehension_evidence"`
}

type SessionTimelineSegmentDTO struct {
	Label         string  `json:"label"`
	OffsetSeconds int     `json:"offset_seconds"`
	EngagementPct float64 `json:"engagement_pct"`
	EventsCount   int     `json:"events_count"`
	Note          string  `json:"note,omitempty"`
}

type SessionKeyMomentDTO struct {
	TimestampLabel string   `json:"timestamp_label"`
	FromSeconds    *float64 `json:"from_seconds,omitempty"`
	ToSeconds      *float64 `json:"to_seconds,omitempty"`
	Kind           string   `json:"kind"` // strength | struggle | distraction
	Description    string   `json:"description"`
}

type SessionAIAnalysisDTO struct {
	Headline          string                `json:"headline"`
	Summary           string                `json:"summary"`
	Strengths         []string              `json:"strengths"`
	AreasToImprove    []string              `json:"areas_to_improve"`
	ParentActionItems []string              `json:"parent_action_items"`
	StudentNextSteps  []string              `json:"student_next_steps"`
	TopicMastery      string                `json:"topic_mastery"`
	KeyMoments        []SessionKeyMomentDTO `json:"key_moments"`
}

type SessionEvaluationItemDTO struct {
	ID                  uuid.UUID  `json:"id"`
	StudentID           uuid.UUID  `json:"student_id"`
	StudentName         string     `json:"student_name,omitempty"`
	SourceType          string     `json:"source_type"`
	SourceSessionID     uuid.UUID  `json:"source_session_id"`
	LessonID            *uuid.UUID `json:"lesson_id,omitempty"`
	CourseID            *uuid.UUID `json:"course_id,omitempty"`
	ClassID             *uuid.UUID `json:"class_id,omitempty"`
	SessionTitle        string     `json:"session_title"`
	ContextTitle        string     `json:"context_title"`
	SessionStartedAt    time.Time  `json:"session_started_at"`
	SessionEndedAt      time.Time  `json:"session_ended_at"`
	DurationSeconds     int        `json:"duration_seconds"`
	ActiveSeconds       int        `json:"active_seconds"`
	OverallScore        int        `json:"overall_score"`
	FocusScore          *int       `json:"focus_score"`
	EngagementScore     *int       `json:"engagement_score"`
	ComprehensionScore  *int       `json:"comprehension_score"`
	DisciplineScore     *int       `json:"discipline_score"`
	PerformanceBand     string     `json:"performance_band"`
	RiskLevel           string     `json:"risk_level"`
	FocusLabel          *string    `json:"focus_label,omitempty"`
	ScoreDelta          *float64   `json:"score_delta,omitempty"`
	Headline            string     `json:"headline"`
	Summary             string     `json:"summary"`
	EvaluationSource    string     `json:"evaluation_source"`
	AIModel             string     `json:"ai_model"`
	NotifiedParentCount int        `json:"notified_parent_count"`
	NotifiedAt          *time.Time `json:"notified_at,omitempty"`
	ParentViewedAt      *time.Time `json:"parent_viewed_at,omitempty"`
	ParentNote          *string    `json:"parent_note,omitempty"`
	ParentNoteAt        *time.Time `json:"parent_note_at,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	// GradesHidden: phụ huynh không có quyền xem điểm (can_view_grades=false) — điểm hiểu bài, kết quả câu hỏi kiểm tra và
	// các câu nhận xét về chúng đã được lược bỏ.
	GradesHidden bool `json:"grades_hidden"`
}

type SessionEvaluationDetailDTO struct {
	SessionEvaluationItemDTO
	Metrics    SessionEvaluationMetricsDTO `json:"metrics"`
	Timeline   []SessionTimelineSegmentDTO `json:"timeline"`
	AIAnalysis SessionAIAnalysisDTO        `json:"ai_analysis"`
}

type SessionEvaluationSummaryDTO struct {
	Total               int      `json:"total"`
	VideoCount          int      `json:"video_count"`
	LiveCount           int      `json:"live_count"`
	AvgOverallScore     *float64 `json:"avg_overall_score"`
	NeedsAttentionCount int      `json:"needs_attention_count"`
	UnreadCount         int      `json:"unread_count"`
}

type SessionEvaluationListResponseDTO struct {
	Items    []SessionEvaluationItemDTO  `json:"items"`
	Summary  SessionEvaluationSummaryDTO `json:"summary"`
	Total    int64                       `json:"total"`
	Page     int                         `json:"page"`
	PageSize int                         `json:"page_size"`
}

type SaveParentEvaluationNoteDTO struct {
	Note string `json:"note"`
}
