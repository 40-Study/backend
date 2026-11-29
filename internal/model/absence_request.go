package model

import (
	"time"

	"github.com/google/uuid"
)

// Trạng thái đơn xin phép vắng (Discord #6). SSOT cho CHECK của absence_requests.status: tag `check:` của
// AbsenceRequest.Status phải khớp slice này (TestAbsenceRequestStatusTagMatchesSSOT).
const (
	AbsenceRequestPending   = "pending"
	AbsenceRequestApproved  = "approved"
	AbsenceRequestRejected  = "rejected"
	AbsenceRequestCancelled = "cancelled" // phụ huynh tự huỷ khi đơn còn chờ duyệt
)

var AbsenceRequestStatuses = []string{
	AbsenceRequestPending, AbsenceRequestApproved, AbsenceRequestRejected, AbsenceRequestCancelled,
}

// AbsenceRequest — phụ huynh xin phép cho con vắng MỘT buổi học của lớp con đang học; giảng viên lớp duyệt/từ chối.
// Duyệt thì điểm danh buổi đó của con thành "excused". Lớp của đơn suy ra từ buổi học (không lưu class_id: SSOT).
//
// Chống trùng bằng DB, không kiểm-rồi-ghi: unique partial index (student_user_id, session_id) WHERE status <> 'rejected' AND
// status <> 'cancelled' (theo CHECK tức là pending/approved; viết phủ định vì tag index của GORM tách option theo dấu phẩy) — mỗi con có tối đa MỘT đơn còn hiệu lực (đang chờ hoặc đã duyệt) cho một buổi, kể cả khi hai
// phụ huynh gửi cùng lúc. Đơn bị từ chối/đã huỷ không chặn đơn mới. Duyệt (pending -> approved) giữ nguyên dòng nên
// không đụng index.
type AbsenceRequest struct {
	ID            uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	ParentUserID  uuid.UUID  `gorm:"type:uuid;not null;index" json:"parent_user_id"`
	StudentUserID uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:uq_absence_requests_active,where:status <> 'rejected' AND status <> 'cancelled'" json:"student_user_id"`
	SessionID     uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:uq_absence_requests_active" json:"session_id"`
	Reason        string     `gorm:"type:text;not null" json:"reason"`
	Status        string     `gorm:"type:varchar(20);not null;default:'pending';index;check:status IN ('pending', 'approved', 'rejected', 'cancelled')" json:"status"`
	ReviewedBy    *uuid.UUID `gorm:"type:uuid" json:"reviewed_by,omitempty"`
	ReviewedAt    *time.Time `json:"reviewed_at,omitempty"`
	ReviewNote    *string    `gorm:"type:text" json:"review_note,omitempty"`
	CreatedAt     time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt     time.Time  `gorm:"autoUpdateTime" json:"updated_at"`

	// Relationships
	Parent   User         `gorm:"foreignKey:ParentUserID;constraint:OnDelete:CASCADE" json:"-"`
	Student  User         `gorm:"foreignKey:StudentUserID;constraint:OnDelete:CASCADE" json:"-"`
	Session  ClassSession `gorm:"foreignKey:SessionID;constraint:OnDelete:CASCADE" json:"-"`
	Reviewer *User        `gorm:"foreignKey:ReviewedBy" json:"-"`
}

func (AbsenceRequest) TableName() string {
	return "absence_requests"
}
