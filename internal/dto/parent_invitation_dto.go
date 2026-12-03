package dto

import (
	"time"

	"github.com/google/uuid"
)

// Học sinh gửi mời phụ huynh
type InviteParentRequestDto struct {
	Email        string  `json:"email" validate:"required,email,max=255"`                                             // email của phụ huynh được mời
	Relationship string  `json:"relationship" default:"parent" validate:"required,oneof=parent guardian grandparent"` // mối quan hệ với học sinh
	Message      *string `json:"message,omitempty" validate:"omitempty,max=500"`                                      // lời nhắn từ học sinh (optional)
}

type RespondInvitationRequestDto struct {
	Action string `json:"action" validate:"required,oneof=accept reject"`
}

// Response sau khi gửi mời
type InviteParentResponseDto struct {
	InvitationID uuid.UUID `json:"invitation_id"`
	Status       string    `json:"status"`        // "invited" hoặc "pending"
	ParentExists bool      `json:"parent_exists"` // email đã có TK?
	Message      string    `json:"message"`       // thông báo cho FE hiển thị
}

// PendingInvitationDto: một lời mời phụ huynh cần phản hồi (GET /invitations/pending). Chỉ trả trường cần hiển thị:
// không có token_hash, không có invitee_email (Discord bug-report: lộ dữ liệu qua API).
type PendingInvitationDto struct {
	ID            uuid.UUID               `json:"id"`
	StudentUserID uuid.UUID               `json:"student_user_id"`
	Relationship  string                  `json:"relationship"` // parent, guardian, grandparent
	Status        string                  `json:"status"`       // invited hoặc pending
	Message       *string                 `json:"message,omitempty"`
	CreatedAt     time.Time               `json:"created_at"`
	ExpiresAt     time.Time               `json:"expires_at"`
	Student       *InvitationStudentDto   `json:"student,omitempty"`
}

// InvitationStudentDto: học viên đã gửi lời mời.
type InvitationStudentDto struct {
	ID        uuid.UUID `json:"id"`
	UserName  string    `json:"user_name"`
	FullName  *string   `json:"full_name,omitempty"`
	AvatarURL *string   `json:"avatar_url,omitempty"`
}

// Học sinh xem invitation đã gửi
type SentInvitationDto struct {
	ID           uuid.UUID `json:"id"`                     // ID của invitation
	InviteeEmail string  `json:"invitee_email"`          // email của phụ huynh được mời
	InviteeName  *string `json:"invitee_name,omitempty"` // tên PH nếu đã có TK
	Status       string  `json:"status"`                 // trạng thái: invited, pending, accepted, rejected, expired, revoked
	Relationship string  `json:"relationship"`           // mối quan hệ: parent, guardian, grandparent
	CreatedAt    string  `json:"created_at"`             // thời gian gửi lời mời
	RespondedAt  *string `json:"responded_at,omitempty"` // thời gian PH respond (accept/reject), null nếu chưa respond
}

// Validate invitation token (public endpoint, khi click link trong email)
type ValidateInvitationTokenDto struct {
	Valid        bool      `json:"valid"`                   // true nếu token hợp lệ và chưa expired
	InvitationID uuid.UUID `json:"invitation_id,omitempty"` // ID của invitation nếu token hợp lệ, null nếu token không hợp lệ
	StudentName  string    `json:"student_name,omitempty"`  // tên học sinh gửi lời mời, dùng để hiển thị trong email
	Relationship string    `json:"relationship,omitempty"`  // mối quan hệ: parent, guardian, grandparent
	HasAccount   bool      `json:"has_account"`             // true nếu email đã có TK
	Email        string    `json:"email,omitempty"`         // email để pre-fill form đăng ký
}
