package dto

import (
	"time"

	"github.com/google/uuid"
)

// CreateAbsenceRequestDTO — POST /parent/children/:id/absence-requests (Discord #6).
type CreateAbsenceRequestDTO struct {
	SessionID string `json:"session_id" validate:"required,uuid"`
	Reason    string `json:"reason" validate:"required,max=1000"`
}

// ReviewAbsenceRequestDTO — POST /absence-requests/:requestId/approve|reject (ghi chú của giảng viên, tuỳ chọn).
type ReviewAbsenceRequestDTO struct {
	Note string `json:"note" validate:"max=1000"`
}

// AbsenceRequestDTO — một đơn xin phép vắng, kèm thông tin buổi học để hai phía hiển thị không phải gọi thêm.
type AbsenceRequestDTO struct {
	ID            uuid.UUID  `json:"id"`
	StudentID     uuid.UUID  `json:"student_id"`
	StudentName   string     `json:"student_name"`
	ParentID      uuid.UUID  `json:"parent_id"`
	ParentName    string     `json:"parent_name"`
	SessionID     uuid.UUID  `json:"session_id"`
	ClassID       uuid.UUID  `json:"class_id"`
	ClassName     string     `json:"class_name"`
	SessionNumber int        `json:"session_number"`
	SessionDate   string     `json:"session_date"` // YYYY-MM-DD
	StartTime     string     `json:"start_time"`   // HH:MM
	EndTime       string     `json:"end_time"`
	Reason        string     `json:"reason"`
	Status        string     `json:"status"` // pending | approved | rejected | cancelled
	ReviewNote    *string    `json:"review_note,omitempty"`
	ReviewedBy    *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedAt    *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
}

// AbsenceRequestListDTO — danh sách đơn có phân trang.
type AbsenceRequestListDTO struct {
	Items    []AbsenceRequestDTO `json:"items"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}
