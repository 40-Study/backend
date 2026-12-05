package dto

import (
	"time"

	"github.com/google/uuid"
)

// CreateAbsenceRequestDTO — POST /parent/children/:id/absence-requests (Discord #6) và POST /student/absence-requests.
// ConfirmWarnings: người gửi đã xem cảnh báo nghỉ nhiều (GET .../preview) và vẫn gửi. Có cảnh báo mà chưa xác nhận thì 409
// ERR_ABSENCE_CONFIRM_REQUIRED kèm absence_stats; không bao giờ chặn hẳn. Route học sinh: thiếu = false. Route phụ huynh:
// THIẾU trường (app mobile bản cũ chưa biết luồng xác nhận) = đã xác nhận; gửi rõ false mới bị 409.
type CreateAbsenceRequestDTO struct {
	SessionID       string `json:"session_id" validate:"required,uuid"`
	Reason          string `json:"reason" validate:"required,max=1000"`
	ConfirmWarnings *bool  `json:"confirm_warnings,omitempty"`
}

// Mã cảnh báo nghỉ nhiều (AbsenceStatsDTO.Warnings[].Code).
const (
	AbsenceWarningMonthly     = "MONTHLY_ABSENCES"     // >= 3 buổi vắng trong tháng của buổi xin nghỉ
	AbsenceWarningClassRate   = "CLASS_ABSENCE_RATE"   // >= 20% số buổi của lớp (tối thiểu 2 buổi vắng)
	AbsenceWarningConsecutive = "CONSECUTIVE_ABSENCES" // >= 3 buổi vắng liên tiếp trong lớp
)

// AbsenceWarningDTO — một cảnh báo (mã ổn định + câu tiếng Việt để hiển thị).
type AbsenceWarningDTO struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// AbsenceStatsDTO — thống kê vắng của học sinh TÍNH CẢ buổi đang xin (mỗi buổi đếm một lần). Một buổi là "vắng" khi điểm
// danh absent/excused hoặc có đơn pending/approved. Chỉ xét buổi chưa huỷ, chưa xoá. "Số buổi của lớp" = mọi buổi chưa huỷ
// của lớp (cả buổi đã qua lẫn sắp tới). Liên tiếp = chuỗi buổi vắng liền nhau (theo ngày + giờ bắt đầu trong các buổi chưa
// huỷ của lớp) có chứa buổi đang xin.
type AbsenceStatsDTO struct {
	Month               string              `json:"month"`                // YYYY-MM của buổi đang xin
	MonthAbsences       int                 `json:"month_absences"`       // mọi lớp, trong tháng đó
	ClassSessions       int                 `json:"class_sessions"`       // số buổi chưa huỷ của lớp
	ClassAbsences       int                 `json:"class_absences"`       // số buổi vắng trong lớp
	ClassAbsenceRate    float64             `json:"class_absence_rate"`   // ClassAbsences / ClassSessions (0..1)
	ConsecutiveAbsences int                 `json:"consecutive_absences"` // độ dài chuỗi vắng liên tiếp chứa buổi đang xin
	Warnings            []AbsenceWarningDTO `json:"warnings"`
}

// AbsencePreviewDTO — GET .../absence-requests/preview?session_id=: buổi định xin và thống kê nếu gửi.
type AbsencePreviewDTO struct {
	SessionID     uuid.UUID       `json:"session_id"`
	ClassID       uuid.UUID       `json:"class_id"`
	ClassName     string          `json:"class_name"`
	SessionNumber int             `json:"session_number"`
	SessionDate   string          `json:"session_date"`
	StartTime     string          `json:"start_time"`
	EndTime       string          `json:"end_time"`
	Stats         AbsenceStatsDTO `json:"absence_stats"`
}

// ReviewAbsenceRequestDTO — POST /absence-requests/:requestId/approve|reject (ghi chú của giảng viên: tuỳ chọn khi duyệt, bắt buộc khi từ chối — kiểm ở service để trả đúng mã lỗi).
type ReviewAbsenceRequestDTO struct {
	Note string `json:"note" validate:"max=1000"`
}

// AbsenceRequestDTO — một đơn xin phép vắng, kèm thông tin buổi học để hai phía hiển thị không phải gọi thêm.
type AbsenceRequestDTO struct {
	ID            uuid.UUID  `json:"id"`
	StudentID     uuid.UUID  `json:"student_id"`
	StudentName   string     `json:"student_name"`
	ParentID      *uuid.UUID `json:"parent_id,omitempty"` // chỉ có khi phụ huynh gửi
	ParentName    string     `json:"parent_name"`         // rỗng khi học sinh tự gửi
	RequesterID   uuid.UUID  `json:"requester_id"`
	RequesterRole string     `json:"requester_role"` // PARENT | STUDENT
	RequesterName string     `json:"requester_name"`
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
	// AbsenceStats: thống kê vắng của học sinh tính cả buổi của đơn (xem AbsenceStatsDTO). Chỉ có ở đơn pending.
	AbsenceStats *AbsenceStatsDTO `json:"absence_stats,omitempty"`
	// AttendanceUpdated: chỉ có ở phản hồi duyệt (approve). false = điểm danh đã là có mặt/đi muộn/có phép nên giữ nguyên.
	AttendanceUpdated *bool `json:"attendance_updated,omitempty"`
}

// AbsenceRequestListDTO — danh sách đơn có phân trang.
type AbsenceRequestListDTO struct {
	Items    []AbsenceRequestDTO `json:"items"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}
