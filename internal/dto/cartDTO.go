package dto

import (
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type AddToCartDTO struct {
	CourseID uuid.UUID `json:"course_id" validate:"required"`
	// ClassID (tuỳ chọn): lớp học viên chọn khi mua khoá này; thiếu = chưa chọn (client cũ vẫn chạy).
	ClassID *uuid.UUID `json:"class_id,omitempty"`
}

// SetCartClassDTO: PUT /cart/:courseID/class — đổi lớp đã chọn của một mục giỏ; class_id null/thiếu = bỏ chọn.
type SetCartClassDTO struct {
	ClassID *uuid.UUID `json:"class_id"`
}

type CartItemResponseDTO struct {
	ID        uuid.UUID `json:"id"`
	CourseID  uuid.UUID `json:"course_id"`
	UserID    uuid.UUID `json:"user_id"`
	CreatedAt string    `json:"created_at"`
	// ClassID/ClassName: lớp đã chọn cho mục này; luôn có mặt, null khi chưa chọn.
	ClassID   *uuid.UUID `json:"class_id"`
	ClassName *string    `json:"class_name"`
	// AlreadyEnrolled: người dùng đã có ghi danh còn hạn ở khoá này (thêm vào giỏ trước khi được ghi danh, hoặc ghi danh
	// qua lớp/lời mời). Không mua lại được: web đánh dấu và không tính vào tổng, thanh toán sẽ bị 409.
	AlreadyEnrolled bool `json:"already_enrolled"`

	// Course info
	Course *CartCourseInfoDTO `json:"course,omitempty"`
}

type CartCourseInfoDTO struct {
	ID               uuid.UUID       `json:"id"`
	Title            string          `json:"title"`
	Slug             string          `json:"slug"`
	ThumbnailURL     string          `json:"thumbnail_url,omitempty"`
	Price            decimal.Decimal `json:"price"`
	DiscountPrice    *decimal.Decimal `json:"discount_price,omitempty"`
	Level            string          `json:"level"`
	DeliveryMode     string          `json:"delivery_mode"`
	InstructorName   string          `json:"instructor_name"`
	TotalDurationMins int            `json:"total_duration_mins"`
	TotalLessons     int             `json:"total_lessons"`
	AverageRating    decimal.Decimal `json:"average_rating"`
	TotalStudents    int             `json:"total_students"`
}

// W1: Total là TỔNG TIỀN giỏ hàng (VND), không phải số lượng — trước đây khai
// kiểu int và không bao giờ được gán giá trị nên luôn hiển thị 0đ trên FE.
type CartListResponseDTO struct {
	Items     []CartItemResponseDTO `json:"items"`
	Total     float64               `json:"total"`
	TotalItem int                   `json:"total_item"`
}

type RemoveFromCartDTO struct {
	CourseIDs []uuid.UUID `json:"course_ids" validate:"required,min=1"`
}
