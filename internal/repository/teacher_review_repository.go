package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// TeacherReviewRepository đọc đánh giá của mọi khoá PUBLISHED (chưa xoá) mà một user là giảng viên — cùng tập khoá
// với thống kê review_count/average_rating của trang giảng viên công khai (PublishedCourseStats).
type TeacherReviewRepository struct {
	db *gorm.DB
}

func NewTeacherReviewRepository(db *gorm.DB) *TeacherReviewRepository {
	return &TeacherReviewRepository{db: db}
}

// TeacherReviewSummary: tổng số đánh giá và điểm trung bình (chưa làm tròn) trên tập khoá nói trên.
type TeacherReviewSummary struct {
	Total   int64
	Average float64
}

func (r *TeacherReviewRepository) scope(ctx context.Context, instructorID uuid.UUID) *gorm.DB {
	return r.db.WithContext(ctx).Model(&model.Review{}).
		Joins("JOIN courses ON courses.id = reviews.course_id AND courses.deleted_at IS NULL").
		Where("courses.instructor_id = ? AND courses.status = ?", instructorID, model.CourseStatusPublished)
}

func (r *TeacherReviewRepository) Summary(ctx context.Context, instructorID uuid.UUID) (TeacherReviewSummary, error) {
	var s TeacherReviewSummary
	err := r.scope(ctx, instructorID).
		Select("COUNT(*) AS total, COALESCE(AVG(reviews.rating), 0) AS average").
		Scan(&s).Error
	return s, err
}

// List: một trang đánh giá, mới nhất trước (id làm khoá phụ để thứ tự ổn định khi trùng thời điểm), kèm người viết
// và khoá học.
func (r *TeacherReviewRepository) List(ctx context.Context, instructorID uuid.UUID, page, pageSize int) ([]model.Review, error) {
	var reviews []model.Review
	err := r.scope(ctx, instructorID).
		Preload("User").Preload("Course").
		Order("reviews.created_at DESC, reviews.id DESC").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Find(&reviews).Error
	return reviews, err
}

// HelpfulCounts: số lượt "hữu ích" của từng đánh giá trong MỘT câu truy vấn (đánh giá không có lượt nào vắng mặt).
func (r *TeacherReviewRepository) HelpfulCounts(ctx context.Context, reviewIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	out := make(map[uuid.UUID]int, len(reviewIDs))
	if len(reviewIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		ReviewID uuid.UUID
		N        int
	}
	err := r.db.WithContext(ctx).Model(&model.ReviewReaction{}).
		Select("review_id, COUNT(*) AS n").
		Where("review_id IN ? AND reaction_type = 'helpful'", reviewIDs).
		Group("review_id").Scan(&rows).Error
	for _, row := range rows {
		out[row.ReviewID] = row.N
	}
	return out, err
}
