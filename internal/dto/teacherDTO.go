package dto

import (
	"time"

	"github.com/google/uuid"
)

type TeacherResponseDTO struct {
	ID uuid.UUID `json:"id"`
	// Không có Email, Phone, DateOfBirth (S3): DTO này phục vụ /teachers (không cần đăng nhập) và danh sách giảng viên
	// của lớp. Email, số điện thoại và ngày sinh chỉ thuộc về chính chủ (hồ sơ của mình) và admin (/users) — thêm lại trường
	// email vào đây làm TestS3_TeacherDTOsKhongCoEmail đỏ.
	UserName   string     `json:"user_name"`
	FullName    *string    `json:"full_name,omitempty"`
	AvatarURL   *string    `json:"avatar_url,omitempty"`
	Bio         *string    `json:"bio,omitempty"`
	IsVerified  bool       `json:"is_verified"`
	IsActive    bool       `json:"is_active"`
	CreatedAt   string     `json:"created_at"`
	UpdatedAt   string     `json:"updated_at"`
}

type TeacherListResponseDTO struct {
	Teachers []TeacherResponseDTO `json:"teachers"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
}

// TeacherStudentDTO (P1 QA 260927 teacher): 1 học viên/1 lượt ghi danh khoá học của giáo viên.
// ClassID/ClassName là con trỏ — chỉ có giá trị khi học viên đó CŨNG đã được xếp vào một lớp của
// cùng khoá; nhiều giáo viên chưa tạo lớp nào nên phần lớn sẽ là nil (không bịa dữ liệu lớp).
type TeacherStudentDTO struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Avatar      *string    `json:"avatar,omitempty"`
	StudentID   *string    `json:"student_id,omitempty"`
	ParentName  *string    `json:"parent_name,omitempty"`
	ParentPhone *string    `json:"parent_phone,omitempty"`
	ClassID     *uuid.UUID `json:"class_id,omitempty"`
	ClassName   *string    `json:"class_name,omitempty"`
	CourseID    *uuid.UUID `json:"course_id,omitempty"`
	CourseName  *string    `json:"course_name,omitempty"`
	Status      string     `json:"status"`
	Progress    *float64   `json:"progress,omitempty"`
	LastActive  *time.Time `json:"last_active,omitempty"`
	EnrolledAt  time.Time  `json:"enrolled_at"`
}

type TeacherStudentListResponseDTO struct {
	Students []TeacherStudentDTO `json:"students"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}

// TeacherContactContextDTO: một khoá/lớp mà giáo viên dạy học viên (danh bạ nhắn tin).
type TeacherContactContextDTO struct {
	CourseID   *uuid.UUID `json:"course_id"`
	CourseName *string    `json:"course_name"`
	ClassID    *uuid.UUID `json:"class_id"`
	ClassName  *string    `json:"class_name"`
	Completed  bool       `json:"completed"`
}

// TeacherContactChildDTO: con của một phụ huynh trong danh bạ.
type TeacherContactChildDTO struct {
	UserID uuid.UUID `json:"user_id"`
	Name   string    `json:"name"`
}

// TeacherContactDTO: MỘT người giáo viên nhắn được. Cố ý KHÔNG có số điện thoại hay email (danh bạ nhắn tin không cần,
// và phụ huynh chưa đồng ý chia sẻ). Học viên có Contexts; phụ huynh có Children (mảng rỗng, không null).
type TeacherContactDTO struct {
	UserID   uuid.UUID                  `json:"user_id"`
	Kind     string                     `json:"kind"`
	Name     string                     `json:"name"`
	UserName string                     `json:"user_name"`
	Avatar   *string                    `json:"avatar"`
	IsOnline bool                       `json:"is_online"`
	// IsBlocked: có chặn ở một trong hai chiều giữa giáo viên và người này; vẫn nằm trong danh bạ, nhưng không tạo được DM mới.
	IsBlocked bool `json:"is_blocked"`
	Contexts []TeacherContactContextDTO `json:"contexts"`
	Children []TeacherContactChildDTO   `json:"children"`
}

// TeacherContactOptionDTO: một mục bộ lọc khoá/lớp. CourseID chỉ có ở lớp (lớp thuộc khoá nào).
type TeacherContactOptionDTO struct {
	ID       uuid.UUID  `json:"id"`
	Name     string     `json:"name"`
	CourseID *uuid.UUID `json:"course_id,omitempty"`
}

type TeacherContactFiltersDTO struct {
	Courses []TeacherContactOptionDTO `json:"courses"`
	Classes []TeacherContactOptionDTO `json:"classes"`
}

// TeacherContactsResponse: phản hồi GET /teachers/me/contacts. Total là số người khớp bộ lọc TRƯỚC khi cắt limit.
type TeacherContactsResponse struct {
	Contacts []TeacherContactDTO      `json:"contacts"`
	Total    int                      `json:"total"`
	Filters  TeacherContactFiltersDTO `json:"filters"`
}
