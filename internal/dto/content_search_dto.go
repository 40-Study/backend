package dto

import "github.com/google/uuid"

// SearchCourseRefDTO: khoá học (đã xuất bản) chứa kết quả, đủ để client điều hướng tới trang khoá theo slug/id.
type SearchCourseRefDTO struct {
	ID           uuid.UUID `json:"id"`
	Slug         string    `json:"slug"`
	Title        string    `json:"title"`
	ThumbnailURL *string   `json:"thumbnail_url,omitempty"`
}

// LessonSearchItemDTO: một bài học khớp từ khoá. Snippet là phần đầu mô tả bài học (không có nội dung bài).
type LessonSearchItemDTO struct {
	LessonID     uuid.UUID          `json:"lesson_id"`
	Title        string             `json:"title"`
	Snippet      *string            `json:"snippet,omitempty"`
	IsPreview    bool               `json:"is_preview"`
	SectionID    uuid.UUID          `json:"section_id"`
	SectionTitle string             `json:"section_title"`
	Course       SearchCourseRefDTO `json:"course"`
}

// QuizSearchItemDTO: một quiz khớp từ khoá. Chỉ tiêu đề và phần đầu mô tả; không bao giờ có câu hỏi hay đáp án.
// lesson_id có khi quiz gắn vào một bài học, vắng khi quiz gắn thẳng vào khoá.
type QuizSearchItemDTO struct {
	QuizID   uuid.UUID          `json:"quiz_id"`
	Title    string             `json:"title"`
	Snippet  *string            `json:"snippet,omitempty"`
	LessonID *uuid.UUID         `json:"lesson_id,omitempty"`
	Course   SearchCourseRefDTO `json:"course"`
}

// SearchPageDTO: một trang kết quả tìm kiếm (bài học hoặc quiz).
type SearchPageDTO[T any] struct {
	Data     []T   `json:"data"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}
