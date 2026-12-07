package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
)

// Learning session (contract C1, plan 261129 web-gap-fill): một lần học viên mở một bài học. Trình phát gửi sự kiện thô
// (pause/seek/tab_hidden/...) theo lô; khi kết thúc, backend tính điểm tập trung theo luật (service/learning_focus_rules.go).

// Loại sự kiện client được gửi. SSOT cho CHECK của learning_session_events.event_type.
const (
	LearningEventPause       = "pause"
	LearningEventPlay        = "play"
	LearningEventSeek        = "seek"
	LearningEventRateChange  = "rate_change"
	LearningEventTabHidden   = "tab_hidden"
	LearningEventTabVisible  = "tab_visible"
	LearningEventWindowBlur  = "window_blur"
	LearningEventWindowFocus = "window_focus"
	LearningEventIdleStart   = "idle_start"
	LearningEventIdleEnd     = "idle_end"
	LearningEventInteraction = "interaction"
)

var LearningEventTypes = []string{
	LearningEventPause, LearningEventPlay, LearningEventSeek, LearningEventRateChange, LearningEventTabHidden,
	LearningEventTabVisible, LearningEventWindowBlur, LearningEventWindowFocus, LearningEventIdleStart,
	LearningEventIdleEnd, LearningEventInteraction,
}

// Nhãn phiên. SSOT cho CHECK của learning_sessions.label.
const (
	LearningLabelEffective   = "effective"
	LearningLabelDistracted  = "distracted"
	LearningLabelSuperficial = "superficial"
	LearningLabelAbandoned   = "abandoned"
)

var LearningLabels = []string{LearningLabelEffective, LearningLabelDistracted, LearningLabelSuperficial, LearningLabelAbandoned}

type LearningSession struct {
	ID              uuid.UUID `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	CreatedAt       time.Time `gorm:"index:idx_learning_sessions_user_created,priority:2" json:"created_at"`
	UserID          uuid.UUID `gorm:"type:uuid;not null;index:idx_learning_sessions_user_created,priority:1" json:"user_id"`
	LessonID        uuid.UUID `gorm:"type:uuid;not null;index" json:"lesson_id"`
	ClientStartedAt time.Time `gorm:"not null" json:"client_started_at"`
	// EventCount: số sự kiện đã nhận — chặn một phiên phình vô hạn (LearningSessionMaxEvents) mà không phải COUNT(*).
	EventCount  int        `gorm:"not null;default:0" json:"event_count"`
	LastEventAt *time.Time `json:"last_event_at,omitempty"`
	EndedAt     *time.Time `gorm:"index" json:"ended_at,omitempty"`

	// Kết quả chốt lúc end. Lưu lại (không tính lại mỗi lần đọc) vì contract yêu cầu end lần 2 trả CÙNG kết quả, và
	// series phụ huynh đọc hàng trăm phiên — công thức đổi về sau không được làm điểm phiên cũ nhảy theo.
	FocusScore    *int           `gorm:"check:focus_score IS NULL OR (focus_score BETWEEN 0 AND 100)" json:"focus_score"`
	Label         *string        `gorm:"type:varchar(20);check:label IS NULL OR label IN ('effective','distracted','superficial','abandoned')" json:"label"`
	ActiveSeconds int            `gorm:"not null;default:0" json:"active_seconds"`
	Suggestions   datatypes.JSON `gorm:"type:jsonb" json:"suggestions"`
	// RecomputePending: có lô sự kiện tới TRONG ân hạn sau end (web gửi events bằng sendBeacon và end bằng fetch keepalive,
	// hai request có thể đảo thứ tự). Lần đọc kết quả kế tiếp tính lại một lần rồi xoá cờ.
	RecomputePending bool `gorm:"not null;default:false" json:"-"`
	// FocusAlertedAt: lúc đã giành quyền báo phụ huynh (child_distracted) cho phiên này. Chốt lần đầu và tính lại do lô tới
	// muộn đều có thể ra distracted/superficial; cột này bảo đảm mỗi phiên chỉ báo MỘT lần (xem ClaimFocusAlert).
	FocusAlertedAt *time.Time `json:"-"`

	User   User   `gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE" json:"-"`
	Lesson Lesson `gorm:"foreignKey:LessonID;constraint:OnDelete:CASCADE" json:"-"`
}

func (LearningSession) TableName() string { return "learning_sessions" }

// LearningSessionEvent: một sự kiện thô. Các cột số để NULL khi loại sự kiện không mang giá trị đó (vd tab_hidden không có
// position). Lưu cột thay vì JSONB để heatmap tua lại lọc thẳng bằng SQL (event_type='seek' AND to_seconds < from_seconds).
type LearningSessionEvent struct {
	ID              int64     `gorm:"primaryKey;autoIncrement" json:"id"`
	SessionID       uuid.UUID `gorm:"type:uuid;not null;index:idx_learning_events_session_at,priority:1" json:"session_id"`
	EventType       string    `gorm:"type:varchar(20);not null;check:event_type IN ('pause','play','seek','rate_change','tab_hidden','tab_visible','window_blur','window_focus','idle_start','idle_end','interaction')" json:"type"`
	AtMs            int64     `gorm:"not null;index:idx_learning_events_session_at,priority:2" json:"at_ms"`
	PositionSeconds *float64  `json:"position_seconds,omitempty"`
	FromSeconds     *float64  `json:"from_seconds,omitempty"`
	ToSeconds       *float64  `json:"to_seconds,omitempty"`
	Rate            *float64  `json:"rate,omitempty"`
	CreatedAt       time.Time `json:"created_at"`

	Session LearningSession `gorm:"foreignKey:SessionID;constraint:OnDelete:CASCADE" json:"-"`
}

func (LearningSessionEvent) TableName() string { return "learning_session_events" }
