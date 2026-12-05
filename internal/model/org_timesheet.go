package model

import (
	"time"

	"github.com/google/uuid"
)

// Trạng thái bảng công của một giảng viên trong một tháng: draft (vừa sinh / số liệu đổi) -> confirmed (giảng
// viên xác nhận) -> approved (tổ chức duyệt). Khoá tháng là cờ riêng ở OrgTimesheetMonth.
const (
	OrgTimesheetDraft     = "draft"
	OrgTimesheetConfirmed = "confirmed"
	OrgTimesheetApproved  = "approved"
)

// OrgTimesheet: số liệu công của một giảng viên trong một tháng ở một tổ chức, SINH từ class_sessions (buổi đã dạy, tính cho
// người dạy thật: người dạy thay chứ không phải giảng viên gốc), session_attendances và livestream_sessions. Month luôn là
// ngày đầu tháng (giờ Asia/Ho_Chi_Minh).
type OrgTimesheet struct {
	ID                 uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrganizationID     uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uq_org_timesheets_org_teacher_month,priority:1" json:"organization_id"`
	TeacherID          uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uq_org_timesheets_org_teacher_month,priority:2;index" json:"teacher_id"`
	Month              time.Time  `gorm:"type:date;not null;uniqueIndex:uq_org_timesheets_org_teacher_month,priority:3" json:"month"`
	SessionsCount      int        `gorm:"not null;default:0" json:"sessions_count"`      // buổi đã dạy (kể cả dạy thay)
	SubstituteSessions int        `gorm:"not null;default:0" json:"substitute_sessions"` // trong đó: buổi dạy thay
	TaughtMinutes      int        `gorm:"not null;default:0" json:"taught_minutes"`      // tổng phút theo giờ buổi học
	AttendanceSessions int        `gorm:"not null;default:0" json:"attendance_sessions"` // buổi đã có điểm danh
	LiveSessions       int        `gorm:"not null;default:0" json:"live_sessions"`       // buổi livestream đã kết thúc do người này host
	LiveMinutes        int        `gorm:"not null;default:0" json:"live_minutes"`        // tổng phút livestream
	Status             string     `gorm:"type:varchar(20);not null;default:'draft';check:chk_org_timesheets_status,status IN ('draft','confirmed','approved')" json:"status"`
	ConfirmedAt        *time.Time `json:"confirmed_at,omitempty"`
	ApprovedAt         *time.Time `json:"approved_at,omitempty"`
	ApprovedBy         *uuid.UUID `gorm:"type:uuid" json:"approved_by,omitempty"`
	CreatedAt          time.Time  `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt          time.Time  `gorm:"autoUpdateTime" json:"updated_at"`

	Organization *Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
	Teacher      *User         `gorm:"foreignKey:TeacherID;constraint:OnDelete:CASCADE" json:"-"`
}

func (OrgTimesheet) TableName() string { return "org_timesheets" }

// OrgTimesheetMonth: tháng đã khoá của một tổ chức. Có dòng = tháng bất biến (không sinh lại, xác nhận, duyệt).
type OrgTimesheetMonth struct {
	ID             uuid.UUID  `gorm:"type:uuid;primaryKey;default:gen_random_uuid()" json:"id"`
	OrganizationID uuid.UUID  `gorm:"type:uuid;not null;uniqueIndex:uq_org_timesheet_months_org_month,priority:1" json:"organization_id"`
	Month          time.Time  `gorm:"type:date;not null;uniqueIndex:uq_org_timesheet_months_org_month,priority:2" json:"month"`
	LockedAt       time.Time  `gorm:"not null" json:"locked_at"`
	LockedBy       *uuid.UUID `gorm:"type:uuid" json:"locked_by,omitempty"`

	Organization *Organization `gorm:"foreignKey:OrganizationID;constraint:OnDelete:CASCADE" json:"-"`
}

func (OrgTimesheetMonth) TableName() string { return "org_timesheet_months" }
