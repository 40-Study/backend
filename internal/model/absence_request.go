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

// Người gửi đơn (absence_requests.requester_role). SSOT cho CHECK của requester_role: tag `check:` của
// AbsenceRequest.RequesterRole phải khớp slice này (TestAbsenceRequestRequesterRoleTagMatchesSSOT).
const (
	AbsenceRequesterParent  = "PARENT"  // phụ huynh xin cho con (parent_user_id = requester_user_id)
	AbsenceRequesterStudent = "STUDENT" // học sinh tự xin (parent_user_id NULL, requester_user_id = student_user_id)
)

var AbsenceRequesterRoles = []string{AbsenceRequesterParent, AbsenceRequesterStudent}

// AbsenceRequest — xin phép vắng MỘT buổi học của lớp học sinh đang học: phụ huynh xin cho con, hoặc học sinh tự xin
// (requester_role). Giảng viên lớp duyệt/từ chối. Duyệt thì điểm danh buổi đó thành "excused" nếu chưa điểm danh hoặc đang
// "absent" (có mặt/đi muộn giữ nguyên). Lớp của đơn suy ra từ buổi học (không lưu class_id: SSOT).
//
// Người gửi: requester_user_id + requester_role. parent_user_id chỉ có khi phụ huynh gửi (đơn học sinh tự gửi để NULL).
// requester_user_id để nullable trên DB vì backend bản cũ (cùng DB dùng chung) vẫn INSERT không có cột này; requester_role
// có DEFAULT 'PARENT' nên dòng của bản cũ vẫn đúng. Đọc người gửi qua RequesterID() (requester_user_id, thiếu thì
// parent_user_id); mỗi lần khởi động RunPostMigrations điền requester_user_id còn thiếu từ parent_user_id.
//
// Chống trùng bằng DB, không kiểm-rồi-ghi: unique partial index (student_user_id, session_id) WHERE status <> 'rejected' AND
// status <> 'cancelled' (theo CHECK tức là pending/approved; viết phủ định vì tag index của GORM tách option theo dấu phẩy) — mỗi con có tối đa MỘT đơn còn hiệu lực (đang chờ hoặc đã duyệt) cho một buổi, kể cả khi hai
// phụ huynh gửi cùng lúc. Đơn bị từ chối/đã huỷ không chặn đơn mới. Duyệt (pending -> approved) giữ nguyên dòng nên
// không đụng index.
type AbsenceRequest struct {
	ID           uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	ParentUserID *uuid.UUID `gorm:"type:uuid;index" json:"parent_user_id,omitempty"`
	// RequesterUserID / RequesterRole: người gửi đơn, xem chú thích kiểu.
	RequesterUserID *uuid.UUID `gorm:"type:uuid;index" json:"requester_user_id,omitempty"`
	RequesterRole   string     `gorm:"type:varchar(20);not null;default:'PARENT';check:requester_role IN ('PARENT', 'STUDENT')" json:"requester_role"`
	StudentUserID   uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:uq_absence_requests_active,where:status <> 'rejected' AND status <> 'cancelled'" json:"student_user_id"`
	SessionID       uuid.UUID  `gorm:"type:uuid;not null;index;uniqueIndex:uq_absence_requests_active" json:"session_id"`
	Reason          string     `gorm:"type:text;not null" json:"reason"`
	Status          string     `gorm:"type:varchar(20);not null;default:'pending';index;check:status IN ('pending', 'approved', 'rejected', 'cancelled')" json:"status"`
	ReviewedBy      *uuid.UUID `gorm:"type:uuid" json:"reviewed_by,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
	ReviewNote      *string    `gorm:"type:text" json:"review_note,omitempty"`
	CreatedAt       time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt       time.Time  `gorm:"autoUpdateTime" json:"updated_at"`

	// Relationships
	Parent    *User        `gorm:"foreignKey:ParentUserID;constraint:OnDelete:CASCADE" json:"-"`
	Requester *User        `gorm:"foreignKey:RequesterUserID;constraint:OnDelete:CASCADE" json:"-"`
	Student   User         `gorm:"foreignKey:StudentUserID;constraint:OnDelete:CASCADE" json:"-"`
	Session   ClassSession `gorm:"foreignKey:SessionID;constraint:OnDelete:CASCADE" json:"-"`
	Reviewer  *User        `gorm:"foreignKey:ReviewedBy" json:"-"`
}

func (AbsenceRequest) TableName() string {
	return "absence_requests"
}

// RequesterID: người gửi đơn. Dòng do backend bản cũ ghi (chưa có requester_user_id) lùi về parent_user_id.
func (r *AbsenceRequest) RequesterID() uuid.UUID {
	if r.RequesterUserID != nil {
		return *r.RequesterUserID
	}
	if r.ParentUserID != nil {
		return *r.ParentUserID
	}
	return uuid.Nil
}
