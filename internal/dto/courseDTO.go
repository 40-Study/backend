package dto

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// Course DTOs

type CreateCourseDTO struct {
	InstructorID      uuid.UUID  `json:"instructor_id" validate:"required"`
	CategoryID        *uuid.UUID `json:"category_id"`
	Title             string     `json:"title" validate:"required,min=2,max=255"`
	ShortDescription  *string    `json:"short_description"`
	Description       *string    `json:"description"`
	ThumbnailURL      *string    `json:"thumbnail_url"`
	PreviewVideoURL   *string    `json:"preview_video_url"`
	Level             string     `json:"level" validate:"omitempty,oneof=beginner intermediate advanced all_levels"`
	// DeliveryMode (tuỳ chọn, mặc định self_paced): self_paced | cohort.
	DeliveryMode      string     `json:"delivery_mode" validate:"omitempty,oneof=self_paced cohort"`
	Language          string     `json:"language" validate:"omitempty,max=10"`
	Price             decimal.Decimal `json:"price"`
	DiscountPrice     *decimal.Decimal `json:"discount_price"`
	DiscountExpiresAt *time.Time `json:"discount_expires_at"`
	Requirements      []string   `json:"requirements"`
	Objectives        []string   `json:"objectives"`
	TargetAudience    []string   `json:"target_audience"`
	IsFree            *bool      `json:"is_free"`
	TagIDs            []uuid.UUID `json:"tag_ids"`
	// OrganizationID: tạo khoá dưới danh nghĩa một tổ chức (người tạo cần ORG_COURSES_MANAGE hoặc vai ORG_TEACHER
	// active trong tổ chức đó). Bỏ trống = khoá cá nhân như cũ.
	OrganizationID *uuid.UUID `json:"organization_id"`
	// CreatorHasCoursesCreate: handler đặt true khi người gọi có COURSES_CREATE (giảng viên). Không đọc từ JSON. Khoá của tổ chức:
	// người chỉ có ORG_COURSES_MANAGE (giáo vụ, quản trị) vẫn tạo được; vai ORG_TEACHER cần cả COURSES_CREATE.
	CreatorHasCoursesCreate bool `json:"-"`
}

type UpdateCourseDTO struct {
	// InstructorID: đổi giảng viên phụ trách. Chỉ khoá thuộc tổ chức, bởi người quản lý tổ chức đó (ORG_COURSES_MANAGE) hoặc
	// admin; người mới phải là giảng viên và là thành viên active của tổ chức.
	InstructorID *uuid.UUID `json:"instructor_id"`
	CategoryID        *uuid.UUID       `json:"category_id"`
	Title             *string          `json:"title" validate:"omitempty,min=2,max=255"`
	ShortDescription  *string          `json:"short_description"`
	Description       *string          `json:"description"`
	ThumbnailURL      *string          `json:"thumbnail_url"`
	PreviewVideoURL   *string          `json:"preview_video_url"`
	Level             *string          `json:"level" validate:"omitempty,oneof=beginner intermediate advanced all_levels"`
	DeliveryMode      *string          `json:"delivery_mode" validate:"omitempty,oneof=self_paced cohort"`
	Language          *string          `json:"language" validate:"omitempty,max=10"`
	Price             *decimal.Decimal `json:"price"`
	DiscountPrice     *decimal.Decimal `json:"discount_price"`
	// DiscountPriceCleared: client gửi `"discount_price": null` hoặc `""` => xoá khuyến mãi. Do
	// UnmarshalJSON đặt (clearable_update_dto.go); DiscountPrice khi đó là nil.
	DiscountPriceCleared bool         `json:"-"`
	DiscountExpiresAt *time.Time       `json:"discount_expires_at"`
	Requirements      []string        `json:"requirements"`
	Objectives        []string        `json:"objectives"`
	TargetAudience    []string        `json:"target_audience"`
	IsFree            *bool           `json:"is_free"`
	IsFeatured        *bool           `json:"is_featured"`
	Status            *string         `json:"status" validate:"omitempty,oneof=draft pending_review published archived"`
	TagIDs            []uuid.UUID      `json:"tag_ids"`

	// ——— Phase 1 §2 (2/4 công tắc khoá học) ———
	Sequential  *bool `json:"sequential"`
	MinVideoPct *int  `json:"min_video_pct" validate:"omitempty,min=1,max=100"`
}

type CourseResponseDTO struct {
	ID                uuid.UUID        `json:"id"`
	InstructorID      uuid.UUID        `json:"instructor_id"`
	// OrganizationID: tổ chức sở hữu khoá, vắng = khoá cá nhân.
	OrganizationID    *uuid.UUID       `json:"organization_id,omitempty"`
	CategoryID        *uuid.UUID       `json:"category_id,omitempty"`
	Title             string           `json:"title"`
	Slug              string           `json:"slug"`
	ShortDescription  *string          `json:"short_description,omitempty"`
	Description       *string          `json:"description,omitempty"`
	ThumbnailURL      *string          `json:"thumbnail_url,omitempty"`
	PreviewVideoURL   *string          `json:"preview_video_url,omitempty"`
	Level             string           `json:"level"`
	DeliveryMode      string           `json:"delivery_mode"`
	Language          string           `json:"language"`
	Price             decimal.Decimal  `json:"price"`
	DiscountPrice     *decimal.Decimal `json:"discount_price,omitempty"`
	DiscountExpiresAt *time.Time       `json:"discount_expires_at,omitempty"`
	TotalDurationMins int              `json:"total_duration_minutes"`
	TotalLessons      int              `json:"total_lessons"`
	TotalStudents     int              `json:"total_students"`
	AverageRating     decimal.Decimal  `json:"average_rating"`
	TotalReviews      int              `json:"total_reviews"`
	Requirements      []string         `json:"requirements,omitempty"`
	Objectives        []string         `json:"objectives,omitempty"`
	TargetAudience    []string         `json:"target_audience,omitempty"`
	Status            string           `json:"status"`
	PublishedAt       *time.Time       `json:"published_at,omitempty"`
	IsFeatured        bool             `json:"is_featured"`
	IsFree            bool             `json:"is_free"`
	Instructor        *CourseInstructorDTO `json:"instructor,omitempty"`
	Category          *CategoryResponseDTO `json:"category,omitempty"`
	Tags              []TagResponseDTO   `json:"tags,omitempty"`
	CreatedAt         time.Time        `json:"created_at"`
	UpdatedAt         time.Time        `json:"updated_at"`

	// ——— Phase 1 §2 ———
	Sequential  bool `json:"sequential"`
	MinVideoPct int  `json:"min_video_pct"`

	// ——— Phase 3 duyệt khoá học ———
	SubmittedAt     *time.Time `json:"submitted_at,omitempty"`
	RejectionReason *string    `json:"rejection_reason,omitempty"`
	// OrgApprovedAt: lúc tổ chức duyệt nội bộ (chỉ khoá của tổ chức). Khoá pending_review của tổ chức mà trường này vắng là đang
	// chờ tổ chức duyệt; có giá trị là đang chờ admin hệ thống.
	OrgApprovedAt *time.Time `json:"org_approved_at,omitempty"`
	ReviewedAt      *time.Time `json:"reviewed_at,omitempty"`
}

type CourseInstructorDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	AvatarURL *string   `json:"avatar,omitempty"`
	Bio       *string   `json:"bio,omitempty"`
}

type CourseDetailDTO struct {
	CourseResponseDTO
	Sections []SectionResponseDTO `json:"sections,omitempty"`
	// Discord #3: app mobile cần biết ngay ở trang chi tiết người xem đã ghi danh chưa (nút "Vào học"
	// hay "Đăng ký") mà không phải tải cả danh sách ghi danh. Không omitempty: khách luôn nhận
	// is_enrolled=false, enrollment_id=null để client không phải phân biệt "thiếu trường" với "false".
	IsEnrolled   bool       `json:"is_enrolled"`
	EnrollmentID *uuid.UUID `json:"enrollment_id"`
	// IntakeSubscriberCount: số học viên đang chờ khai giảng (đăng ký báo mở lớp, chưa được báo). CHỈ chủ khoá/admin nhận (GET
	// /courses/:id); phản hồi công khai không có khoá này.
	IntakeSubscriberCount *int `json:"intake_subscriber_count,omitempty"`
}

type CourseListResponseDTO struct {
	Courses  []CourseResponseDTO `json:"courses"`
	Total    int64               `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"page_size"`
}

type CourseFilterParams struct {
	CategoryID *uuid.UUID `query:"category_id"`
	InstructorID *uuid.UUID `query:"instructor_id"`
	Level      string     `query:"level"`
	Status     string     `query:"status"`
	Keyword    string     `query:"keyword"`
	IsFree     *bool      `query:"is_free"`
	IsFeatured *bool      `query:"is_featured"`
	MinPrice   *float64   `query:"min_price"`
	MaxPrice   *float64   `query:"max_price"`
	TagIDs     []uuid.UUID `query:"tag_ids"`
	// OrganizationID: chỉ route danh sách của tổ chức đặt từ tham số URL đã qua kiểm quyền (không đọc từ query).
	OrganizationID *uuid.UUID `query:"-"`
	// OrgApproval: lọc duyệt nội bộ (pending | approved), chỉ route danh sách của tổ chức đặt.
	OrgApproval string `query:"-"`
	// HideLockedPartners: chỉ handler cửa hàng công khai đặt (không đọc từ query).
	HideLockedPartners bool `query:"-"`
	Page       int        `query:"page"`
	PageSize   int        `query:"page_size"`
}

// Convert Course model to CourseResponseDTO
func ToCourseResponse(c interface{}) *CourseResponseDTO {
	return nil // Implemented in service layer with proper relations
}
