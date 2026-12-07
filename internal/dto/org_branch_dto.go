package dto

import (
	"time"

	"github.com/google/uuid"
)

// org_branch_dto.go (GD1 B1d): chi nhánh, phòng học và lịch tổng của tổ chức.

type CreateOrgBranchDTO struct {
	Name    string  `json:"name" validate:"required,max=255"`
	Address *string `json:"address" validate:"omitempty,max=500"`
	Status  *string `json:"status" validate:"omitempty,oneof=active inactive"`
}

type UpdateOrgBranchDTO struct {
	Name    *string `json:"name" validate:"omitempty,max=255"`
	Address *string `json:"address" validate:"omitempty,max=500"`
	Status  *string `json:"status" validate:"omitempty,oneof=active inactive"`
}

type OrgBranchResponseDTO struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	Name           string    `json:"name"`
	Address        *string   `json:"address,omitempty"`
	Status         string    `json:"status"`
	RoomCount      int64     `json:"room_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type CreateOrgRoomDTO struct {
	BranchID uuid.UUID `json:"branch_id" validate:"required"`
	Name     string    `json:"name" validate:"required,max=255"`
	Capacity *int      `json:"capacity" validate:"omitempty,min=1,max=100000"`
	Status   *string   `json:"status" validate:"omitempty,oneof=active inactive"`
}

// UpdateOrgRoomDTO: capacity null trong JSON không phân biệt được với "không gửi", nên xoá sức chứa bằng clear_capacity=true.
type UpdateOrgRoomDTO struct {
	BranchID      *uuid.UUID `json:"branch_id"`
	Name          *string    `json:"name" validate:"omitempty,max=255"`
	Capacity      *int       `json:"capacity" validate:"omitempty,min=1,max=100000"`
	ClearCapacity bool       `json:"clear_capacity"`
	Status        *string    `json:"status" validate:"omitempty,oneof=active inactive"`
}

type OrgRoomResponseDTO struct {
	ID             uuid.UUID `json:"id"`
	OrganizationID uuid.UUID `json:"organization_id"`
	BranchID       uuid.UUID `json:"branch_id"`
	BranchName     string    `json:"branch_name"`
	Name           string    `json:"name"`
	Capacity       *int      `json:"capacity,omitempty"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// OrgScheduleQuery: GET /organizations/:organization_id/schedule. from/to: YYYY-MM-DD (bắt buộc, tối đa 62 ngày).
type OrgScheduleQuery struct {
	From      string
	To        string
	BranchID  *uuid.UUID
	RoomID    *uuid.UUID
	TeacherID *uuid.UUID
}

type OrgScheduleRoomDTO struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	Capacity   *int       `json:"capacity,omitempty"`
	BranchID   *uuid.UUID `json:"branch_id,omitempty"`
	BranchName *string    `json:"branch_name,omitempty"`
	// Source: "session" = phòng riêng của buổi, "class" = phòng mặc định của lớp.
	Source string `json:"source"`
	// Deleted: phòng đã bị xoá mềm (buổi cũ vẫn giữ id).
	Deleted bool `json:"deleted,omitempty"`
}

type OrgScheduleTeacherDTO struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// Role: primary | assistant | substitute.
	Role string `json:"role"`
	// Absent: giảng viên đã được duyệt nghỉ buổi này và buổi chưa có người dạy thay (đơn duyệt "không cần người dạy thay").
	Absent bool `json:"absent"`
}

// OrgScheduleTeacherConflictDTO: các buổi khác trùng giờ có chung giảng viên này. SessionIDs: buổi của CHÍNH tổ chức (xem
// được chi tiết); OtherOrgSessionIDs: buổi của tổ chức khác hoặc lớp cá nhân, chỉ có id (không lộ lớp/tổ chức).
type OrgScheduleTeacherConflictDTO struct {
	TeacherID          uuid.UUID   `json:"teacher_id"`
	SessionIDs         []uuid.UUID `json:"session_ids"`
	OtherOrgSessionIDs []uuid.UUID `json:"other_org_session_ids"`
}

type OrgScheduleConflictsDTO struct {
	// Room: buổi khác (cùng tổ chức) dùng cùng phòng, trùng giờ.
	Room    []uuid.UUID                     `json:"room"`
	Teacher []OrgScheduleTeacherConflictDTO `json:"teacher"`
}

type OrgScheduleEntryDTO struct {
	SessionID           uuid.UUID               `json:"session_id"`
	ClassID             uuid.UUID               `json:"class_id"`
	ClassName           string                  `json:"class_name"`
	CourseName          *string                 `json:"course_name,omitempty"`
	SessionNumber       int                     `json:"session_number"`
	Date                string                  `json:"date"`
	DayOfWeek           int                     `json:"day_of_week"`
	StartTime           string                  `json:"start_time"`
	EndTime             string                  `json:"end_time"`
	Status              string                  `json:"status"`
	Topic               *string                 `json:"topic,omitempty"`
	SubstituteTeacherID *uuid.UUID              `json:"substitute_teacher_id,omitempty"`
	Room                *OrgScheduleRoomDTO     `json:"room"`
	Teachers            []OrgScheduleTeacherDTO `json:"teachers"`
	// TeacherAbsent: có giảng viên của buổi đã được duyệt nghỉ mà chưa có người dạy thay (xem Teachers[].Absent).
	TeacherAbsent bool                    `json:"teacher_absent"`
	HasConflict   bool                    `json:"has_conflict"`
	Conflicts     OrgScheduleConflictsDTO `json:"conflicts"`
}

type OrgScheduleResponseDTO struct {
	From    string                `json:"from"`
	To      string                `json:"to"`
	Entries []OrgScheduleEntryDTO `json:"entries"`
	// ConflictCount: số buổi trong danh sách có ít nhất một trùng lịch.
	ConflictCount int `json:"conflict_count"`
}
