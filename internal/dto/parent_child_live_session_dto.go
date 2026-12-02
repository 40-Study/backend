package dto

import (
	"time"

	"github.com/google/uuid"
)

// ParentChildLiveSessionDto: một buổi live của lớp con đang học (GET /parent/children/:id/live-sessions). status là
// trạng thái hiển thị (buổi quá giờ chưa bắt đầu là "ended", như GET /livestream). has_recording = có ít nhất một bản ghi
// completed, mở bằng GET /livestream/:id/recordings.
type ParentChildLiveSessionDto struct {
	ID             uuid.UUID  `json:"id"`
	Title          string     `json:"title"`
	ClassID        uuid.UUID  `json:"class_id"`
	ClassName      string     `json:"class_name"`
	Status         string     `json:"status"`
	ScheduledAt    *time.Time `json:"scheduled_at"`
	ScheduledEndAt *time.Time `json:"scheduled_end_at"`
	StartedAt      *time.Time `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at"`
	HasRecording   bool       `json:"has_recording"`
}

// ParentChildLiveSessionsResponseDto: cùng envelope với GET /livestream (LivestreamListDTO).
type ParentChildLiveSessionsResponseDto struct {
	Data     []ParentChildLiveSessionDto `json:"data"`
	Total    int64                       `json:"total"`
	Page     int                         `json:"page"`
	PageSize int                         `json:"page_size"`
}
