package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
)

// Truy vấn cho insight (#10) và gợi ý khoá học (#7) của phụ huynh. Trả dữ liệu thô theo khoảng [from, to); việc chia
// mốc (ngày/tuần) và so sánh kỳ trước làm ở service để một lần đọc phục vụ cả chỉ số tổng lẫn chuỗi.

// ChildGradePoint: một đầu điểm của con.
type ChildGradePoint struct {
	GradedAt time.Time
	Score    decimal.Decimal
	MaxScore decimal.Decimal
}

// ListChildGradesBetween: điểm ĐÃ CHỐT của con chấm trong [from, to).
func (r *ParentChildReadRepository) ListChildGradesBetween(ctx context.Context, childID uuid.UUID, from, to time.Time) ([]ChildGradePoint, error) {
	var rows []ChildGradePoint
	err := r.db.WithContext(ctx).Model(&model.Grade{}).
		Select("graded_at, score, max_score").
		Where("student_id = ? AND is_final = TRUE AND graded_at >= ? AND graded_at < ?", childID, from, to).
		Order("graded_at").
		Scan(&rows).Error
	return rows, err
}

// ChildSubmissionPoint: một lần nộp của con.
type ChildSubmissionPoint struct {
	AssignmentID uuid.UUID
	CreatedAt    time.Time
}

// ListChildSubmissionsBetween: bài nộp của con trong [from, to). Bỏ `system_error` (Judge0 không chấm được, không phải
// con nộp lỗi) như ListMySubmissionSummaries.
func (r *ParentChildReadRepository) ListChildSubmissionsBetween(ctx context.Context, childID uuid.UUID, from, to time.Time) ([]ChildSubmissionPoint, error) {
	var rows []ChildSubmissionPoint
	err := r.db.WithContext(ctx).Model(&model.Submission{}).
		Select("assignment_id, created_at").
		Where("user_id = ? AND created_at >= ? AND created_at < ?", childID, from, to).
		Where("verdict IS DISTINCT FROM 'system_error'").
		Order("created_at").
		Scan(&rows).Error
	return rows, err
}

// CountChildOverdueBetween: bài tập (đã xuất bản, lớp con đang học) có hạn nộp trong [from, to) mà con CHƯA nộp lần
// nào — cùng định nghĩa "overdue" của danh sách /assignments. Service truyền to <= now để bài chưa tới hạn không bị
// tính.
func (r *ParentChildReadRepository) CountChildOverdueBetween(ctx context.Context, childID uuid.UUID, from, to time.Time) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Assignment{}).
		Where("assignments.is_published = ?", true).
		Where(`assignments.class_id IN (SELECT sc.class_id FROM student_classes sc JOIN classes c ON c.id = sc.class_id AND c.deleted_at IS NULL
			WHERE sc.student_id = ? AND sc.status = 'active')`, childID).
		Where("assignments.end_time >= ? AND assignments.end_time < ?", from, to).
		Where(`NOT EXISTS (SELECT 1 FROM submissions s WHERE s.assignment_id = assignments.id AND s.user_id = ? AND s.deleted_at IS NULL)`, childID).
		Count(&n).Error
	return n, err
}

// CountChildAttendanceBetween: số bản ghi điểm danh của con theo trạng thái, cho các buổi có ngày (cột date, giờ Việt
// Nam) trong [fromDay, toDay).
func (r *ParentChildReadRepository) CountChildAttendanceBetween(ctx context.Context, childID uuid.UUID, fromDay, toDay string) (map[model.AttendanceStatus]int, error) {
	var rows []struct {
		Status model.AttendanceStatus
		N      int
	}
	err := r.db.WithContext(ctx).Table("session_attendances sa").
		Select("sa.status, COUNT(*) AS n").
		Joins("JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL").
		Where("sa.student_id = ? AND cs.date >= ? AND cs.date < ?", childID, fromDay, toDay).
		Group("sa.status").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[model.AttendanceStatus]int, len(rows))
	for _, row := range rows {
		out[row.Status] = row.N
	}
	return out, nil
}

// ChildCourseCategoryIDs: danh mục của các khoá con đang/đã học — qua ghi danh khoá và qua lớp (lớp gắn khoá).
func (r *ParentChildReadRepository) ChildCourseCategoryIDs(ctx context.Context, childID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`SELECT DISTINCT c.category_id FROM courses c
		WHERE c.category_id IS NOT NULL AND (
			c.id IN (SELECT e.course_id FROM enrollments e WHERE e.user_id = ? AND e.deleted_at IS NULL)
			OR c.id IN (SELECT cl.course_id FROM student_classes sc JOIN classes cl ON cl.id = sc.class_id AND cl.deleted_at IS NULL
				WHERE sc.student_id = ? AND sc.status IN ('active','completed') AND cl.course_id IS NOT NULL))`,
		childID, childID).Scan(&ids).Error
	return ids, err
}

// ListRecommendableCourses: khoá ĐÃ XUẤT BẢN, chưa xoá, con chưa ghi danh, không nằm trong excludeIDs; categoryIDs khác
// rỗng thì chỉ lấy khoá thuộc các danh mục đó. Xếp theo số học viên rồi điểm đánh giá (khoá nhiều người học và được
// đánh giá cao là gợi ý an toàn nhất khi chưa có tín hiệu cá nhân nào khác). Preload giống GET /courses để dựng DTO.
func (r *ParentChildReadRepository) ListRecommendableCourses(ctx context.Context, childID uuid.UUID, categoryIDs, excludeIDs []uuid.UUID, limit int) ([]model.Course, error) {
	q := r.db.WithContext(ctx).Model(&model.Course{}).
		Where("courses.status = ?", model.CourseStatusPublished).
		Where("NOT " + CourseOfLockedPartnerSQL).
		Where("courses.id NOT IN (SELECT e.course_id FROM enrollments e WHERE e.user_id = ? AND e.deleted_at IS NULL)", childID)
	if len(categoryIDs) > 0 {
		q = q.Where("courses.category_id IN ?", categoryIDs)
	}
	if len(excludeIDs) > 0 {
		q = q.Where("courses.id NOT IN ?", excludeIDs)
	}
	var courses []model.Course
	err := q.Preload("Instructor").Preload("Category").Preload("Tags").
		Order("courses.total_students DESC, courses.average_rating DESC, courses.published_at DESC NULLS LAST, courses.id").
		Limit(limit).
		Find(&courses).Error
	return courses, err
}
