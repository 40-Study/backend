package dto

import (
	"time"

	"github.com/google/uuid"
)

// CreateTeacherLeaveRequestDTO — POST /me/leave-requests: giảng viên xin nghỉ một buổi, có thể đề xuất người dạy thay.
type CreateTeacherLeaveRequestDTO struct {
	SessionID           string  `json:"session_id" validate:"required,uuid"`
	Reason              string  `json:"reason" validate:"required,max=1000"`
	SubstituteTeacherID *string `json:"substitute_teacher_id" validate:"omitempty,uuid"`
}

// TeacherLeaveRequestDTO — một đơn xin nghỉ của giảng viên, kèm thông tin buổi học để hiển thị không phải gọi thêm.
type TeacherLeaveRequestDTO struct {
	ID                    uuid.UUID  `json:"id"`
	TeacherID             uuid.UUID  `json:"teacher_id"`
	TeacherName           string     `json:"teacher_name,omitempty"` // người xin nghỉ, để màn duyệt hiển thị không phải gọi thêm
	SessionID             uuid.UUID  `json:"session_id"`
	ClassID               uuid.UUID  `json:"class_id"`
	ClassName             string     `json:"class_name"`
	SessionNumber         int        `json:"session_number"`
	SessionDate           string     `json:"session_date"` // YYYY-MM-DD
	StartTime             string     `json:"start_time"`   // HH:MM
	EndTime               string     `json:"end_time"`
	Reason                string     `json:"reason"`
	Status                string     `json:"status"` // pending | approved | rejected | cancelled
	SubstituteTeacherID   *uuid.UUID `json:"substitute_teacher_id,omitempty"`
	SubstituteTeacherName *string    `json:"substitute_teacher_name,omitempty"`
	ReviewNote            *string    `json:"review_note,omitempty"`
	ReviewedBy            *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedAt            *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

// TeacherLeaveRequestListDTO — danh sách đơn có phân trang.
type TeacherLeaveRequestListDTO struct {
	Items    []TeacherLeaveRequestDTO `json:"items"`
	Total    int64                    `json:"total"`
	Page     int                      `json:"page"`
	PageSize int                      `json:"page_size"`
}

// ReviewTeacherLeaveRequestDTO — POST /leave-requests/:requestId/approve | reject (người có quyền duyệt).
// Approve: SubstituteTeacherID (tuỳ chọn) chọn/đổi người dạy thay; bỏ trống = giữ người giảng viên đã đề xuất (nếu có).
// Reject: Note là lý do từ chối, bắt buộc (kiểm ở service để trả đúng mã lỗi); SubstituteTeacherID bị bỏ qua.
type ReviewTeacherLeaveRequestDTO struct {
	SubstituteTeacherID *string `json:"substitute_teacher_id" validate:"omitempty,uuid"`
	Note                string  `json:"note" validate:"max=1000"`
}
