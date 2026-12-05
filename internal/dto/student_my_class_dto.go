package dto

import "github.com/google/uuid"

// StudentMyClassDTO: một lớp học viên đang học, trong GET /me/classes. Khác MyClassDTO (một lớp mỗi khoá) ở chỗ liệt kê MỌI lớp,
// kể cả lớp không gắn khoá (course_id/course_title vắng).
type StudentMyClassDTO struct {
	ClassID       uuid.UUID  `json:"class_id"`
	ClassName     string     `json:"class_name"`
	Status        string     `json:"status"`
	IsEnded       bool       `json:"is_ended"`
	PartnerLocked bool       `json:"partner_locked"`
	CourseID      *uuid.UUID `json:"course_id,omitempty"`
	CourseTitle   *string    `json:"course_title,omitempty"`
}
