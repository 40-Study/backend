package dto

import "github.com/google/uuid"

// StartClassNowDTO: POST /classes/:classId/sessions/start-now. Thiếu duration_minutes thì 60.
type StartClassNowDTO struct {
	DurationMinutes int    `json:"duration_minutes" validate:"omitempty,min=30,max=240"`
	Topic           string `json:"topic" validate:"omitempty,max=200"`
	// SessionID: "Thử mở lại" sau 503 ERR_ROOM_NOT_OPEN (lấy session_id trong body lỗi). Có thì chỉ mở phòng của đúng buổi này,
	// không tạo buổi mới; buổi không còn diễn ra thì 409 ERR_START_NOW_SESSION_GONE.
	SessionID *uuid.UUID `json:"session_id,omitempty"`
}

// StartClassNowResponseDTO: buổi học vừa mở và phòng live của nó. JoinURL là đường dẫn trang web của phòng
// (/rooms/:livestream_id, trang đó vào phòng qua POST /livestream/:id/join); AlreadyRunning = true khi buổi đang diễn ra đã có sẵn (bấm lặp) và được trả lại thay vì tạo thêm.
type StartClassNowResponseDTO struct {
	SessionID      uuid.UUID `json:"session_id"`
	ClassID        uuid.UUID `json:"class_id"`
	LivestreamID   uuid.UUID `json:"livestream_id"`
	RoomName       string    `json:"room_name"`
	JoinURL        string    `json:"join_url"`
	Date           string    `json:"date"`       // YYYY-MM-DD
	StartTime      string    `json:"start_time"` // HH:MM
	EndTime        string    `json:"end_time"`
	AlreadyRunning bool      `json:"already_running"`
}
