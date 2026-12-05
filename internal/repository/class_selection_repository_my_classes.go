package repository

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// MemberClassRow: một lớp userID đang học, kèm tên khoá (nil khi lớp không gắn khoá hoặc khoá đã xoá mềm).
type MemberClassRow struct {
	model.Class
	CourseTitle *string `gorm:"column:course_title"`
}

// MemberClasses: MỌI lớp chưa xoá mềm mà userID đang là thành viên (cùng điều kiện "active" với StudentClassExists), kể cả lớp
// không gắn khoá và lớp đã kết thúc/lưu trữ; mới tham gia trước. Nguồn của GET /me/classes (MemberClassesInCourse chỉ trả lớp của
// một khoá).
func (r *ClassSelectionRepository) MemberClasses(ctx context.Context, userID uuid.UUID) ([]MemberClassRow, error) {
	var out []MemberClassRow
	err := r.db.WithContext(ctx).Table("classes AS c").
		Select("c.*, co.title AS course_title").
		Joins("JOIN student_classes sc ON sc.class_id = c.id").
		Joins("LEFT JOIN courses co ON co.id = c.course_id AND co.deleted_at IS NULL").
		Where("c.deleted_at IS NULL AND sc.student_id = ? AND "+
			"(sc.status = 'active' OR sc.status = '' OR sc.status IS NULL)", userID).
		Order("sc.enrolled_at DESC, sc.created_at DESC, c.id ASC").
		Scan(&out).Error
	return out, err
}
