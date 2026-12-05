package dto

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Class DTOs

type CreateClassDTO struct {
	Name        string     `json:"name" validate:"required,min=2,max=255"`
	Description *string    `json:"description"`
	CourseID    *uuid.UUID `json:"course_id"`
	// OrganizationID: tạo lớp trong một tổ chức (người tạo phải là thành viên active). Bỏ trống = lớp cá nhân.
	OrganizationID *uuid.UUID `json:"organization_id"`
	MaxStudents    *int       `json:"max_students" validate:"omitempty,min=1"`
	StartDate      *string    `json:"start_date"`
	EndDate        *string    `json:"end_date"`
	// RoomID (GD1 B1d): phòng mặc định, chỉ lớp có organization_id; phòng phải thuộc đúng tổ chức đó và đang hoạt động.
	RoomID *uuid.UUID `json:"room_id"`

	// PrimaryTeacherID (GD1 B1c): giảng viên chính của lớp tổ chức, chỉ người có ORG_CLASSES_MANAGE (hoặc admin) gửi được.
	// Phải là giảng viên có vai active trong tổ chức đó. Bỏ trống = người tạo (nếu là giảng viên), không thì lớp chưa có.
	PrimaryTeacherID *uuid.UUID `json:"primary_teacher_id"`
}

type UpdateClassDTO struct {
	Name        *string    `json:"name" validate:"omitempty,min=2,max=255"`
	Description *string    `json:"description"`
	CourseID    *uuid.UUID `json:"course_id"`
	Status      *string    `json:"status" validate:"omitempty,oneof=draft active archived"`
	MaxStudents *int       `json:"max_students" validate:"omitempty,min=1"`
	StartDate   *string    `json:"start_date"`
	EndDate     *string    `json:"end_date"`
	// RoomID / ClearRoom (GD1 B1d): đổi / gỡ phòng mặc định của lớp tổ chức (room_id null không phân biệt được với "không
	// gửi", nên gỡ bằng clear_room=true).
	RoomID    *uuid.UUID `json:"room_id"`
	ClearRoom bool       `json:"clear_room"`
}

type ClassResponseDTO struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Description    *string    `json:"description,omitempty"`
	CourseID       *uuid.UUID `json:"course_id,omitempty"`
	OrganizationID *uuid.UUID `json:"organization_id,omitempty"`
	RoomID         *uuid.UUID `json:"room_id,omitempty"` // GD1 B1d: phòng mặc định của lớp tổ chức
	Status         string     `json:"status"`
	MaxStudents    *int       `json:"max_students,omitempty"`
	StartDate      *time.Time `json:"start_date,omitempty"`
	EndDate        *time.Time `json:"end_date,omitempty"`
	TeacherCount   int64      `json:"teacher_count"`
	StudentCount   int64      `json:"student_count"`
	CreatedAt      string     `json:"created_at"`
	UpdatedAt      string     `json:"updated_at"`
	// IsEnded (QA-B-12): lớp "active" đã qua end_date (theo ngày giờ VN), tính lúc đọc, không có cột lưu. Status giữ
	// nguyên giá trị đã lưu (draft/active/archived) để bộ lọc và luồng lưu trữ không đổi nghĩa.
	IsEnded bool `json:"is_ended"`
	// CanManage / CanAssignTeachers (B-12): có ở GET /classes/:id và GET /classes/me, tính theo ĐÚNG luật quyền của các
	// thao tác ghi (ensureClassManageWrite, ensureClassOwner) để UI ẩn nút khi không có quyền. omitempty: vắng = không
	// có quyền (hoặc endpoint không tính cờ), UI không được suy ra quyền từ vai trò.
	CanManage         bool `json:"can_manage,omitempty"`
	CanAssignTeachers bool `json:"can_assign_teachers,omitempty"`
	// TeacherRole: chỉ GET /classes/me. Vai của người gọi trong lớp: primary/assistant (teacher_classes) hoặc
	// "substitute" (chỉ dạy thay một buổi, xem substitute_access_window.go; không có quyền quản lý lớp).
	TeacherRole string `json:"teacher_role,omitempty"`
	// CourseName: chỉ GET /classes/me, tên khoá của lớp (vắng khi lớp không gắn khoá hoặc khoá đã xoá).
	CourseName *string `json:"course_name,omitempty"`
	// AccessOpensAt: chỉ GET /classes/me, chỉ dòng dạy thay mà cửa sổ truy cập CHƯA mở (buổi sắp tới): lúc cửa sổ mở
	// (RFC3339, giờ VN). Dòng như vậy là dòng tối giản (xem MarshalJSON): GET /classes/:id còn trả 404 tới lúc đó.
	AccessOpensAt *string `json:"access_opens_at,omitempty"`
}

// substitutePendingClassJSON: dạng JSON của dòng dạy thay chưa tới cửa sổ truy cập. Chỉ đủ để gắn buổi trong thời khoá
// biểu với lớp; không mô tả, ngày, sĩ số... vì chi tiết lớp còn đóng với người dạy thay.
type substitutePendingClassJSON struct {
	ID                uuid.UUID  `json:"id"`
	Name              string     `json:"name"`
	CourseID          *uuid.UUID `json:"course_id,omitempty"`
	CourseName        *string    `json:"course_name,omitempty"`
	TeacherRole       string     `json:"teacher_role"`
	CanManage         bool       `json:"can_manage"`
	CanAssignTeachers bool       `json:"can_assign_teachers"`
	AccessOpensAt     string     `json:"access_opens_at"`
}

// MarshalJSON: dòng có AccessOpensAt chỉ xuất dạng tối giản (hai cờ luôn false); mọi dòng khác như struct.
func (c ClassResponseDTO) MarshalJSON() ([]byte, error) {
	if c.AccessOpensAt != nil {
		return json.Marshal(substitutePendingClassJSON{
			ID: c.ID, Name: c.Name, CourseID: c.CourseID, CourseName: c.CourseName,
			TeacherRole: c.TeacherRole, AccessOpensAt: *c.AccessOpensAt,
		})
	}
	type plain ClassResponseDTO
	return json.Marshal(plain(c))
}

// EnrollableStudentDTO (B-12): một dòng ở ô chọn học viên để ghi danh. Không có email (xem StudentRepository.SearchEnrollable).
type EnrollableStudentDTO struct {
	ID        uuid.UUID `json:"id"`
	UserName  string    `json:"user_name"`
	FullName  *string   `json:"full_name,omitempty"`
	AvatarURL *string   `json:"avatar_url,omitempty"`
}

// AssignableTeacherDTO (W2-A): một dòng ở ô chọn giảng viên để gán vào lớp. Không có email, cùng dạng EnrollableStudentDTO.
type AssignableTeacherDTO struct {
	ID        uuid.UUID `json:"id"`
	UserName  string    `json:"user_name"`
	FullName  *string   `json:"full_name,omitempty"`
	AvatarURL *string   `json:"avatar_url,omitempty"`
}

type ClassListResponseDTO struct {
	Classes  []ClassResponseDTO `json:"classes"`
	Total    int64              `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
}

// TeacherClass DTOs

type AssignTeacherDTO struct {
	TeacherID uuid.UUID `json:"teacher_id" validate:"required"`
	Role      string    `json:"role" validate:"omitempty,oneof=primary assistant"`
}

// ChangeTeacherRoleDTO — PUT /classes/:id/teachers/:teacherId: đổi vai giảng viên đã gán. role=primary hoán vai với giảng viên chính cũ.
type ChangeTeacherRoleDTO struct {
	Role string `json:"role" validate:"required,oneof=primary assistant"`
}

type AssignTeachersDTO struct {
	Teachers []AssignTeacherDTO `json:"teachers" validate:"required,min=1,dive"`
}

type TeacherClassResponseDTO struct {
	ID         uuid.UUID           `json:"id"`
	TeacherID  uuid.UUID           `json:"teacher_id"`
	ClassID    uuid.UUID           `json:"class_id"`
	Role       string              `json:"role"`
	AssignedAt string              `json:"assigned_at"`
	Teacher    *TeacherResponseDTO `json:"teacher,omitempty"`
}

type TeacherClassListResponseDTO struct {
	Teachers []TeacherClassResponseDTO `json:"teachers"`
	Total    int64                     `json:"total"`
	Page     int                       `json:"page"`
	PageSize int                       `json:"page_size"`
}

// StudentClass DTOs

type EnrollStudentDTO struct {
	StudentID uuid.UUID `json:"student_id" validate:"required"`
}

type StudentClassResponseDTO struct {
	ID         uuid.UUID `json:"id"`
	StudentID  uuid.UUID `json:"student_id"`
	ClassID    uuid.UUID `json:"class_id"`
	EnrolledAt string    `json:"enrolled_at"`
	Status     string    `json:"status"`
	UserName   string    `json:"user_name"`
	FullName   *string   `json:"full_name,omitempty"`
	AvatarURL  *string   `json:"avatar_url,omitempty"`
}

type StudentClassListResponseDTO struct {
	Students []StudentClassResponseDTO `json:"students"`
	Total    int64                     `json:"total"`
	Page     int                       `json:"page"`
	PageSize int                       `json:"page_size"`
}
