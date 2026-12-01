package dto

import "github.com/google/uuid"

// TeacherReviewCourseDTO: khoá học mà đánh giá thuộc về, đủ để client mở trang khoá (theo slug hoặc id).
type TeacherReviewCourseDTO struct {
	ID    uuid.UUID `json:"id"`
	Title string    `json:"title"`
	Slug  string    `json:"slug"`
}

// TeacherReviewDTO: một đánh giá khoá học trong danh sách đánh giá của giảng viên. Phần chung (tác giả, điểm,
// nội dung, lượt hữu ích) giống hệt GET /courses/:courseId/reviews; thêm `course` vì danh sách gộp nhiều khoá.
type TeacherReviewDTO struct {
	ReviewResponseDTO
	Course TeacherReviewCourseDTO `json:"course"`
}

// TeacherReviewListDTO: GET /teachers/:id/reviews. `total` là tổng số đánh giá (cũng là số dòng để phân trang),
// `average_rating` là trung bình trên MỌI đánh giá đó (2 chữ số thập phân, 0 khi chưa có).
type TeacherReviewListDTO struct {
	Data          []TeacherReviewDTO `json:"data"`
	Total         int64              `json:"total"`
	Page          int                `json:"page"`
	PageSize      int                `json:"page_size"`
	AverageRating float64            `json:"average_rating"`
}
