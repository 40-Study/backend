package dto

// Ngữ cảnh phòng live cho tool MCP của giảng viên quản trị buổi: người trong phòng, câu hỏi nhanh và mức tập trung.
// Chỉ có tên hiển thị như phòng học đang hiện; không có email, số điện thoại hay id người dùng.

const (
	LiveParticipantInRoom = "in_room"
	LiveParticipantLeft   = "left"
	LiveParticipantKicked = "kicked"
)

type LiveRoomParticipantDTO struct {
	UserName string  `json:"user_name"`
	Role     string  `json:"role"`
	Status   string  `json:"status"`
	JoinedAt string  `json:"joined_at"`
	LeftAt   *string `json:"left_at,omitempty"`
	KickedAt *string `json:"kicked_at,omitempty"`
}

type LiveRoomParticipantsDTO struct {
	InRoom int `json:"in_room"`
	Left   int `json:"left"`
	Kicked int `json:"kicked"`
	// Total: tổng số dòng người tham gia; Items có thể ngắn hơn khi phòng quá đông (Truncated = true).
	Total     int                      `json:"total"`
	Truncated bool                     `json:"truncated"`
	Items     []LiveRoomParticipantDTO `json:"items"`
}

type LiveRoomPollVoterDTO struct {
	UserName    string `json:"user_name"`
	OptionIndex int    `json:"option_index"`
}

type LiveRoomPollDTO struct {
	Question      string                 `json:"question"`
	Kind          string                 `json:"kind"`
	Status        string                 `json:"status"`
	Revealed      bool                   `json:"revealed"`
	Options       []string               `json:"options"`
	Counts        []int                  `json:"counts"`
	VoterCount    int                    `json:"voter_count"`
	EligibleCount int                    `json:"eligible_count"`
	CorrectOption *int                   `json:"correct_option,omitempty"`
	CreatedAt     string                 `json:"created_at"`
	ClosedAt      *string                `json:"closed_at,omitempty"`
	Voters        []LiveRoomPollVoterDTO `json:"voters"`
}

type LiveRoomAttentionStudentDTO struct {
	UserName       string  `json:"user_name"`
	Bins           int     `json:"bins"`
	AvgFocusScore  float64 `json:"avg_focus_score"`
	DriftingBins   int     `json:"drifting_bins"`
	DistractedBins int     `json:"distracted_bins"`
	CameraOnBins   int     `json:"camera_on_bins"`
}

type LiveRoomAttentionDTO struct {
	// BinSeconds: độ dài một bin; số phút ≈ bins * BinSeconds / 60.
	BinSeconds int                           `json:"bin_seconds"`
	Students   []LiveRoomAttentionStudentDTO `json:"students"`
}

// LiveRoomOverviewDTO: toàn bộ ngữ cảnh phòng của một buổi. Trạng thái giơ tay không có vì máy chủ không lưu.
type LiveRoomOverviewDTO struct {
	SessionID    string                  `json:"session_id"`
	Title        string                  `json:"title"`
	Status       string                  `json:"status"`
	StartedAt    *string                 `json:"started_at,omitempty"`
	EndedAt      *string                 `json:"ended_at,omitempty"`
	Participants LiveRoomParticipantsDTO `json:"participants"`
	Polls        []LiveRoomPollDTO       `json:"polls"`
	Attention    LiveRoomAttentionDTO    `json:"attention"`
}
