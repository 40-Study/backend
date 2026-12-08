package dto

import (
	"time"

	"github.com/google/uuid"
)

// CreateLivePollDTO: tạo câu hỏi nhanh. kind=understanding dùng bộ lựa chọn cố định (options bỏ qua, question có thể
// trống); kind=choice cần 2-6 lựa chọn. correct_option chỉ dành cho kind=choice (đánh dấu đáp án đúng ngay khi tạo).
type CreateLivePollDTO struct {
	Question      string   `json:"question"`
	Options       []string `json:"options"`
	Kind          string   `json:"kind"`
	CorrectOption *int     `json:"correct_option"`
}

// VoteLivePollDTO: option_index là chỉ số (từ 0) trong options của câu hỏi.
type VoteLivePollDTO struct {
	OptionIndex *int `json:"option_index"`
}

// SetLivePollCorrectDTO: correct_option null để bỏ đánh dấu đáp án.
type SetLivePollCorrectDTO struct {
	CorrectOption *int `json:"correct_option"`
}

// LivePollVoterDTO: ai chọn gì, chỉ trả cho người quản trị phiên.
type LivePollVoterDTO struct {
	UserID      uuid.UUID `json:"user_id"`
	UserName    string    `json:"user_name"`
	OptionIndex int       `json:"option_index"`
}

// LivePollResultsDTO: số liệu gộp. Học viên chỉ nhận khi giáo viên đã công bố hoặc đóng câu hỏi; voters chỉ có ở
// endpoint kết quả dành cho người quản trị.
type LivePollResultsDTO struct {
	Counts        []int              `json:"counts"`
	VoterCount    int                `json:"voter_count"`
	EligibleCount int                `json:"eligible_count"`
	CorrectOption *int               `json:"correct_option,omitempty"`
	Voters        []LivePollVoterDTO `json:"voters,omitempty"`
}

// LivePollDTO: câu hỏi nhanh theo góc nhìn người gọi. Results nil nghĩa là chưa được xem; MyOption chỉ có ở REST.
type LivePollDTO struct {
	ID             uuid.UUID           `json:"id"`
	SessionID      uuid.UUID           `json:"session_id"`
	Question       string              `json:"question"`
	Options        []string            `json:"options"`
	Kind           string              `json:"kind"`
	Status         string              `json:"status"`
	Revealed       bool                `json:"revealed"`
	ResultsVisible bool                `json:"results_visible"`
	CreatedAt      time.Time           `json:"created_at"`
	ClosedAt       *time.Time          `json:"closed_at,omitempty"`
	MyOption       *int                `json:"my_option,omitempty"`
	Results        *LivePollResultsDTO `json:"results,omitempty"`
}
