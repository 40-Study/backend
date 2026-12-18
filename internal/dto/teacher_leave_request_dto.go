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
	ID          uuid.UUID `json:"id"`
	TeacherID   uuid.UUID `json:"teacher_id"`
	TeacherName string    `json:"teacher_name,omitempty"` // người xin nghỉ, để màn duyệt hiển thị không phải gọi thêm
	SessionID   uuid.UUID `json:"session_id"`
	ClassID     uuid.UUID `json:"class_id"`
	ClassName   string    `json:"class_name"`
	// OrganizationID: tổ chức sở hữu lớp (nil = lớp cá nhân). Web khu tổ chức và nhật ký dùng để gắn đơn với tổ chức.
	OrganizationID        *uuid.UUID `json:"organization_id,omitempty"`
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
	// FeeLocked: lớp của tổ chức đang quá hạn phí sàn — người duyệt theo vai tổ chức chỉ xem được, duyệt/từ chối bị 403
	// PLATFORM_FEE_EXPIRED. Chỉ có ở luồng duyệt (/leave-requests), luôn false với admin hệ thống.
	FeeLocked bool `json:"fee_locked,omitempty"`
	// CancelsSessionWithoutSubstitute: chỉ có ở luồng duyệt, với đơn pending — duyệt mà KHÔNG chọn người dạy thay thì buổi sẽ bị huỷ
	// (người xin nghỉ là người đang dạy buổi). false = buổi giữ nguyên (trợ giảng, đã có người khác dạy thay, lớp có nhiều giảng viên chính).
	CancelsSessionWithoutSubstitute bool `json:"cancels_session_without_substitute,omitempty"`
	// SessionOutcome: điều đã xảy ra với buổi học khi đơn được duyệt, một trong LeaveOutcome*. Có ở mọi đơn approved (suy ra từ
	// trạng thái hiện tại của buổi và người dạy thay của đơn, không lưu cột riêng); rỗng với đơn chưa duyệt.
	// SessionCancel (buổi bù, số buổi dồn bài) chỉ có ở phản hồi duyệt / tự duyệt lúc buổi vừa bị huỷ.
	SessionOutcome string                  `json:"session_outcome,omitempty"`
	SessionCancel  *SessionCancelResultDTO `json:"session_cancel,omitempty"`
	// MakeupSessionDate (YYYY-MM-DD): ngày buổi bù được thêm khi buổi của đơn bị huỷ (SessionOutcome = session_cancelled). Chỉ có ở
	// danh sách/chi tiết đơn của chính giảng viên (/me/leave-requests); không có khi buổi huỷ không có bài để bù.
	MakeupSessionDate *string `json:"makeup_session_date,omitempty"`
}

// SessionOutcome của một đơn xin nghỉ đã duyệt.
const (
	LeaveOutcomeSubstituteAssigned = "substitute_assigned" // buổi giao cho người dạy thay
	LeaveOutcomeSessionCancelled   = "session_cancelled"   // không có người dạy thay: buổi bị huỷ (bài dồn, học viên/phụ huynh được báo)
	LeaveOutcomeSessionUnchanged   = "session_unchanged"   // người xin nghỉ không phải người đang dạy buổi này: buổi giữ nguyên
)

// TeacherLeaveRequestListDTO — danh sách đơn có phân trang.
type TeacherLeaveRequestListDTO struct {
	Items    []TeacherLeaveRequestDTO `json:"items"`
	Total    int64                    `json:"total"`
	Page     int                      `json:"page"`
	PageSize int                      `json:"page_size"`
}

// TeacherLeaveReviewQuery — bộ lọc GET /leave-requests (handler đã parse id; ngày dạng YYYY-MM-DD, service kiểm).
//   - ClassID: chỉ đơn của lớp này.
//   - OrganizationID: chỉ đơn của lớp thuộc tổ chức này; người gọi phải có ORG_LEAVE_APPROVE ở đó (hoặc là admin).
//   - TeacherID: chỉ đơn của giảng viên này. From/To: ngày của BUỔI xin nghỉ, gồm cả hai đầu.
type TeacherLeaveReviewQuery struct {
	ClassID        *uuid.UUID
	OrganizationID *uuid.UUID
	TeacherID      *uuid.UUID
	Status         string
	From           string
	To             string
	Page           int
	PageSize       int
}

// ReviewTeacherLeaveRequestDTO — POST /leave-requests/:requestId/approve | reject (người có quyền duyệt).
// Approve: SubstituteTeacherID (tuỳ chọn) chọn/đổi người dạy thay; bỏ trống = giữ người giảng viên đã đề xuất (nếu có).
// Reject: Note là lý do từ chối, bắt buộc (kiểm ở service để trả đúng mã lỗi); SubstituteTeacherID bị bỏ qua.
type ReviewTeacherLeaveRequestDTO struct {
	SubstituteTeacherID *string `json:"substitute_teacher_id" validate:"omitempty,uuid"`
	Note                string  `json:"note" validate:"max=1000"`
}

// LeaveSubstituteCandidateDTO — một dòng của GET /leave-requests/:requestId/substitute-candidates. Busy = có buổi khác trùng giờ
// với buổi trong đơn (chọn người này thì duyệt trả 409 ERR_SUBSTITUTE_BUSY).
type LeaveSubstituteCandidateDTO struct {
	ID        uuid.UUID `json:"id"`
	UserName  string    `json:"user_name"`
	FullName  *string   `json:"full_name,omitempty"`
	AvatarURL *string   `json:"avatar_url,omitempty"`
	Busy      bool      `json:"busy"`
}
