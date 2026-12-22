package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Study session analytics: persisted attention bins, 2-minute intervention quizzes, and the transcript/chapter archive taken
// when a session ends. The post-session AI report lives in session_evaluations. Camera frames are never stored; a bin only holds counters computed in
// the browser. A scope is one lesson video (scope_type=vod, scope_id=lesson id) or one live room (scope_type=live,
// scope_id=livestream session id); VOD rows are per learner, live rows are per learner within the room.

const (
	StudyScopeVOD  = "vod"
	StudyScopeLive = "live"

	AttentionStateFocused    = "focused"
	AttentionStateDrifting   = "drifting"
	AttentionStateDistracted = "distracted"

	InterventionStatusOpen      = "open"
	InterventionStatusSubmitted = "submitted"
)

// SessionAttentionBin: 30-second attention bin. (user_id, scope_type, scope_id, bin_start_sec) is unique so a retried
// Observe batch overwrites the same bin instead of double counting.
type SessionAttentionBin struct {
	ID                 uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt          time.Time `gorm:"index" json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
	UserID             uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_session_attention_bin_key,priority:1" json:"user_id"`
	ScopeType          string    `gorm:"type:varchar(8);not null;uniqueIndex:idx_session_attention_bin_key,priority:2;check:scope_type IN ('vod','live')" json:"scope_type"`
	ScopeID            uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_session_attention_bin_key,priority:3;index:idx_session_attention_bin_scope,priority:2" json:"scope_id"`
	BinStartSec        int       `gorm:"not null;uniqueIndex:idx_session_attention_bin_key,priority:4;check:bin_start_sec >= 0" json:"bin_start_sec"`
	OnTabSeconds       float64   `gorm:"not null;default:0" json:"on_tab_seconds"`
	GazeAlignedSeconds *float64  `json:"gaze_aligned_seconds"` // nil when the camera was off
	TakingNotesSeconds float64   `gorm:"not null;default:0" json:"taking_notes_seconds"`
	LookAwaySeconds    float64   `gorm:"not null;default:0" json:"look_away_seconds"`
	FaceAbsentSeconds  float64   `gorm:"not null;default:0" json:"face_absent_seconds"`
	DrowsySeconds      float64   `gorm:"not null;default:0" json:"drowsy_seconds"`
	InteractionCount   int       `gorm:"not null;default:0" json:"interaction_count"`
	FocusScore         float64   `gorm:"not null;default:0;check:focus_score BETWEEN 0 AND 100" json:"focus_score"`
	State              string    `gorm:"type:varchar(12);not null;default:'focused';check:state IN ('focused','drifting','distracted')" json:"state"`
	CameraMode         string    `gorm:"type:varchar(3);not null;default:'off';check:camera_mode IN ('on','off')" json:"camera_mode"`
	CalibrationQuality string    `gorm:"type:varchar(16);not null;default:'none';check:calibration_quality IN ('none','initial','quiz_calibrated')" json:"calibration_quality"`
	// SharingOff: học sinh đã tắt "Chia sẻ trạng thái" trong phòng live lúc gửi bin, nên không dùng bin này để báo phụ
	// huynh giữa buổi. Lưu theo nghĩa NGƯỢC (mặc định false) có chủ đích: GORM bỏ qua giá trị zero khi Create, nên một cột
	// bool `default:true` sẽ âm thầm ghi true cho cả bin gửi false. Client cũ không gửi gì = false (đang chia sẻ).
	SharingOff bool `gorm:"not null;default:false" json:"sharing_off"`
}

func (SessionAttentionBin) TableName() string { return "session_attention_bins" }

// SessionQuizIntervention: one 1..3 question quiz issued when the learner drifted. Questions keeps the answer key and
// explanations server side; the learner-facing response strips them until submit.
type SessionQuizIntervention struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	UserID      uuid.UUID `gorm:"type:uuid;not null;index:idx_session_quiz_user_scope,priority:1;uniqueIndex:idx_session_quiz_one_open,priority:1,where:status = 'open'" json:"user_id"`
	ScopeType   string    `gorm:"type:varchar(8);not null;index:idx_session_quiz_user_scope,priority:2;uniqueIndex:idx_session_quiz_one_open,priority:2,where:status = 'open';check:scope_type IN ('vod','live')" json:"scope_type"`
	ScopeID     uuid.UUID `gorm:"type:uuid;not null;index:idx_session_quiz_user_scope,priority:3;uniqueIndex:idx_session_quiz_one_open,priority:3,where:status = 'open'" json:"scope_id"`
	TriggerSec  float64   `gorm:"not null" json:"trigger_sec"`
	Reason      string    `gorm:"type:varchar(200);not null;default:''" json:"reason"`
	IssuedAt    time.Time `gorm:"not null" json:"issued_at"`
	Deadline    time.Time `gorm:"not null" json:"deadline"`
	WindowStart float64   `gorm:"not null" json:"window_start"`
	WindowEnd   float64   `gorm:"not null" json:"window_end"`

	Questions datatypes.JSON `gorm:"type:jsonb;not null" json:"-"`
	Status    string         `gorm:"type:varchar(10);not null;default:'open';check:status IN ('open','submitted')" json:"status"`

	SubmittedAt     *time.Time     `json:"submitted_at"`
	Answers         datatypes.JSON `gorm:"type:jsonb" json:"-"`
	Results         datatypes.JSON `gorm:"type:jsonb" json:"-"`
	Correct         int            `gorm:"not null;default:0" json:"correct"`
	Total           int            `gorm:"not null;default:0" json:"total"`
	TimedOut        bool           `gorm:"not null;default:false" json:"timed_out"`
	ResponseSeconds float64        `gorm:"not null;default:0" json:"response_seconds"`
	WeakConcepts    datatypes.JSON `gorm:"type:jsonb" json:"-"`

	// PostQuizRecoveryScore: average focus_score of the bins that arrive in the 2 minutes after submit. Filled lazily the
	// first time analytics are read after the window closed, then kept.
	PostQuizRecoveryScore *float64 `json:"post_quiz_recovery_score"`
}

func (SessionQuizIntervention) TableName() string { return "session_quiz_interventions" }

// SessionTranscriptChunk: archived transcript segment (text, timestamps and speaker only; never audio).
type SessionTranscriptChunk struct {
	ID          uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	ScopeType   string    `gorm:"type:varchar(8);not null;uniqueIndex:idx_session_transcript_chunk_key,priority:1;check:scope_type IN ('vod','live')" json:"scope_type"`
	ScopeID     uuid.UUID `gorm:"type:uuid;not null;uniqueIndex:idx_session_transcript_chunk_key,priority:2" json:"scope_id"`
	Seq         int       `gorm:"not null;uniqueIndex:idx_session_transcript_chunk_key,priority:3" json:"seq"`
	StartSec    float64   `gorm:"not null" json:"start_sec"`
	EndSec      float64   `gorm:"not null" json:"end_sec"`
	Text        string    `gorm:"type:text;not null" json:"text"`
	SpeakerRole string    `gorm:"type:varchar(10);not null;default:''" json:"speaker_role"`
	SpeakerName string    `gorm:"type:varchar(120);not null;default:''" json:"speaker_name"`
	SpeakerID   string    `gorm:"type:varchar(64);not null;default:''" json:"speaker_id"`
}

func (SessionTranscriptChunk) TableName() string { return "session_transcript_chunks" }

// SessionChapterSummary: archived 5-minute rolling chapter.
type SessionChapterSummary struct {
	ID           uuid.UUID      `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt    time.Time      `json:"created_at"`
	ScopeType    string         `gorm:"type:varchar(8);not null;uniqueIndex:idx_session_chapter_key,priority:1;check:scope_type IN ('vod','live')" json:"scope_type"`
	ScopeID      uuid.UUID      `gorm:"type:uuid;not null;uniqueIndex:idx_session_chapter_key,priority:2" json:"scope_id"`
	ChapterIndex int            `gorm:"not null;uniqueIndex:idx_session_chapter_key,priority:3" json:"chapter_index"`
	StartSec     float64        `gorm:"not null" json:"start_sec"`
	EndSec       float64        `gorm:"not null" json:"end_sec"`
	Title        string         `gorm:"type:varchar(300);not null" json:"title"`
	KeyPoints    datatypes.JSON `gorm:"type:jsonb;not null;default:'[]'" json:"key_points"`
	StudentQAs   datatypes.JSON `gorm:"type:jsonb;not null;default:'[]'" json:"student_qas"`
	Concepts     datatypes.JSON `gorm:"type:jsonb;not null;default:'[]'" json:"concepts"`
}

func (SessionChapterSummary) TableName() string { return "session_chapter_summaries" }
