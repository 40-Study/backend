package model

import (
	"time"

	"github.com/google/uuid"
)

// Loại và trạng thái của câu hỏi nhanh trong buổi live.
const (
	LivePollKindChoice        = "choice"
	LivePollKindUnderstanding = "understanding"

	LivePollStatusOpen   = "open"
	LivePollStatusClosed = "closed"

	LivePollMinOptions      = 2
	LivePollMaxOptions      = 6
	LivePollMaxOptionRunes  = 80
	LivePollMaxQuestionRune = 300
)

// LivePollUnderstandingOptions là bộ lựa chọn cố định của "Kiểm tra mức hiểu bài".
var LivePollUnderstandingOptions = []string{"Hiểu rồi", "Hơi mơ hồ", "Chưa hiểu"}

// LivePoll là câu hỏi nhanh giáo viên mở trong buổi live. Revealed=false thì học viên chưa thấy kết quả; đóng câu hỏi
// cũng cho học viên thấy (xem ResultsVisible). CorrectOption chỉ có với kind=choice khi giáo viên đã đánh dấu đáp án.
type LivePoll struct {
	BaseModel
	LivestreamSessionID uuid.UUID  `gorm:"type:uuid;not null;index:idx_live_polls_session" json:"livestream_session_id"`
	CreatedBy           uuid.UUID  `gorm:"type:uuid;not null" json:"created_by"`
	Question            string     `gorm:"type:varchar(300);not null" json:"question"`
	Options             []string   `gorm:"type:jsonb;serializer:json;not null" json:"options"`
	Kind                string     `gorm:"type:varchar(20);not null;default:'choice';check:chk_live_polls_kind,kind IN ('choice','understanding')" json:"kind"`
	Status              string     `gorm:"type:varchar(10);not null;default:'open';check:chk_live_polls_status,status IN ('open','closed')" json:"status"`
	Revealed            bool       `gorm:"not null;default:false" json:"revealed"`
	CorrectOption       *int       `gorm:"type:smallint" json:"correct_option,omitempty"`
	ClosedAt            *time.Time `gorm:"type:timestamptz" json:"closed_at,omitempty"`
	// EligibleCount: số học viên của phòng chốt lúc đóng câu hỏi (nil khi còn mở: tính theo phòng hiện tại).
	EligibleCount *int `gorm:"type:integer" json:"eligible_count,omitempty"`

	Session *LivestreamSession `gorm:"foreignKey:LivestreamSessionID;constraint:OnDelete:CASCADE" json:"-"`
	Creator *User              `gorm:"foreignKey:CreatedBy" json:"-"`
}

func (LivePoll) TableName() string { return "live_polls" }

// ResultsVisible: học viên chỉ thấy số liệu sau khi giáo viên công bố hoặc đóng câu hỏi.
func (p LivePoll) ResultsVisible() bool { return p.Revealed || p.Status == LivePollStatusClosed }

// LivePollVote là phiếu của một người cho một câu hỏi; (poll_id, user_id) là khoá chính nên mỗi người một phiếu và
// bầu lại chỉ đổi lựa chọn.
type LivePollVote struct {
	PollID      uuid.UUID `gorm:"type:uuid;primaryKey" json:"poll_id"`
	UserID      uuid.UUID `gorm:"type:uuid;primaryKey" json:"user_id"`
	OptionIndex int       `gorm:"type:smallint;not null" json:"option_index"`
	CreatedAt   time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt   time.Time `gorm:"autoUpdateTime" json:"updated_at"`

	Poll *LivePoll `gorm:"foreignKey:PollID;constraint:OnDelete:CASCADE" json:"-"`
	User *User     `gorm:"foreignKey:UserID" json:"-"`
}

func (LivePollVote) TableName() string { return "live_poll_votes" }
