package model

import (
	"time"

	"github.com/google/uuid"
)

// Trạng thái đơn xin nghỉ của giảng viên. SSOT cho CHECK của teacher_leave_requests.status: tag `check:` của
// TeacherLeaveRequest.Status phải khớp slice này (TestTeacherLeaveRequestStatusTagMatchesSSOT).
const (
	TeacherLeavePending   = "pending"
	TeacherLeaveApproved  = "approved"
	TeacherLeaveRejected  = "rejected"
	TeacherLeaveCancelled = "cancelled" // giảng viên tự rút đơn khi còn chờ duyệt
)

var TeacherLeaveStatuses = []string{
	TeacherLeavePending, TeacherLeaveApproved, TeacherLeaveRejected, TeacherLeaveCancelled,
}

// TeacherLeaveRequest — giảng viên xin nghỉ MỘT buổi học của lớp mình dạy, có thể đề xuất người dạy thay. Lớp của đơn
// suy ra từ buổi học (không lưu class_id: SSOT), cùng cách AbsenceRequest.
//
// Chống trùng bằng DB: mỗi giảng viên có tối đa MỘT đơn còn hiệu lực (đang chờ hoặc đã duyệt) cho một buổi
// (unique partial index; viết phủ định vì tag index của GORM tách option theo dấu phẩy). Đơn bị từ chối/đã rút không chặn đơn mới.
type TeacherLeaveRequest struct {
	ID                  uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	TeacherID           uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:uq_teacher_leave_requests_active,where:status <> 'rejected' AND status <> 'cancelled'" json:"teacher_id"`
	SessionID           uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:uq_teacher_leave_requests_active" json:"session_id"`
	Reason              string     `gorm:"type:text;not null" json:"reason"`
	SubstituteTeacherID *uuid.UUID `gorm:"type:uuid" json:"substitute_teacher_id,omitempty"`
	Status              string     `gorm:"type:varchar(20);not null;default:'pending';index;check:status IN ('pending', 'approved', 'rejected', 'cancelled')" json:"status"`
	ReviewedBy          *uuid.UUID `gorm:"type:uuid" json:"reviewed_by,omitempty"`
	ReviewedAt          *time.Time `json:"reviewed_at,omitempty"`
	ReviewNote          *string    `gorm:"type:text" json:"review_note,omitempty"`
	CreatedAt           time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt           time.Time  `gorm:"autoUpdateTime" json:"updated_at"`

	// Relationships
	Teacher    User         `gorm:"foreignKey:TeacherID;constraint:OnDelete:CASCADE" json:"-"`
	Session    ClassSession `gorm:"foreignKey:SessionID;constraint:OnDelete:CASCADE" json:"-"`
	Substitute *User        `gorm:"foreignKey:SubstituteTeacherID;constraint:OnDelete:SET NULL" json:"-"`
	Reviewer   *User        `gorm:"foreignKey:ReviewedBy" json:"-"`
}

func (TeacherLeaveRequest) TableName() string {
	return "teacher_leave_requests"
}
