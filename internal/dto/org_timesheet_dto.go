package dto

import (
	"time"

	"github.com/google/uuid"
)

// OrgTimesheetResponse: một dòng bảng công. Persisted=false (ID nil) là bản xem trước tính tại chỗ, chưa được sinh.
type OrgTimesheetResponse struct {
	ID                 *uuid.UUID `json:"id,omitempty"`
	OrganizationID     uuid.UUID  `json:"organization_id"`
	TeacherID          uuid.UUID  `json:"teacher_id"`
	TeacherName        string     `json:"teacher_name"`
	Month              string     `json:"month"`
	SessionsCount      int        `json:"sessions_count"`
	SubstituteSessions int        `json:"substitute_sessions"`
	TaughtMinutes      int        `json:"taught_minutes"`
	AttendanceSessions int        `json:"attendance_sessions"`
	LiveSessions       int        `json:"live_sessions"`
	LiveMinutes        int        `json:"live_minutes"`
	Status             string     `json:"status"`
	Persisted          bool       `json:"persisted"`
	ConfirmedAt        *time.Time `json:"confirmed_at,omitempty"`
	ApprovedAt         *time.Time `json:"approved_at,omitempty"`
}

// OrgTimesheetMonthResponse: bảng công cả tháng của tổ chức.
type OrgTimesheetMonthResponse struct {
	FeeLocked bool                   `json:"fee_locked"`
	Month     string                 `json:"month"`
	Locked    bool                   `json:"locked"`
	LockedAt  *time.Time             `json:"locked_at,omitempty"`
	Items     []OrgTimesheetResponse `json:"items"`
}

// OrgTimesheetSessionItem: một buổi học nằm trong bảng công (đối chiếu số liệu).
type OrgTimesheetSessionItem struct {
	SessionID          uuid.UUID `json:"session_id"`
	ClassID            uuid.UUID `json:"class_id"`
	ClassName          string    `json:"class_name"`
	Date               string    `json:"date"`
	StartTime          string    `json:"start_time"`
	EndTime            string    `json:"end_time"`
	Minutes            int       `json:"minutes"`
	IsSubstitute       bool      `json:"is_substitute"`
	AttendanceRecorded bool      `json:"attendance_recorded"`
}

// OrgMyTimesheetResponse: bảng công của chính người gọi trong một tháng, kèm các buổi để đối chiếu trước khi xác nhận.
type OrgMyTimesheetResponse struct {
	FeeLocked bool                      `json:"fee_locked"`
	Month     string                    `json:"month"`
	Locked    bool                      `json:"locked"`
	Timesheet OrgTimesheetResponse      `json:"timesheet"`
	Sessions  []OrgTimesheetSessionItem `json:"sessions"`
}

type OrgTimesheetOrganizationResponse struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	FeeLocked bool      `json:"fee_locked"`
}
