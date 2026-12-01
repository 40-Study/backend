package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// CourseIntakeRepository: đăng ký "báo khi khoá học theo lớp mở lớp" (course_intake_subscriptions).
type CourseIntakeRepository struct {
	db *gorm.DB
}

func NewCourseIntakeRepository(db *gorm.DB) *CourseIntakeRepository {
	return &CourseIntakeRepository{db: db}
}

// pendingScope: dòng còn chờ báo (notified_at rỗng) của một khoá.
func (r *CourseIntakeRepository) pendingScope(ctx context.Context, courseID uuid.UUID) *gorm.DB {
	return r.db.WithContext(ctx).Model(&model.CourseIntakeSubscription{}).
		Where("course_id = ? AND notified_at IS NULL", courseID)
}

// IsSubscribed: người dùng có dòng đang chờ báo của khoá không (đã báo rồi = false).
func (r *CourseIntakeRepository) IsSubscribed(ctx context.Context, courseID, userID uuid.UUID) (bool, error) {
	var n int64
	err := r.pendingScope(ctx, courseID).Where("user_id = ?", userID).Limit(1).Count(&n).Error
	return n > 0, err
}

// Subscribe idempotent: tạo dòng, hoặc đặt notified_at về rỗng khi dòng đã có (đăng ký lại sau khi đã được báo).
func (r *CourseIntakeRepository) Subscribe(ctx context.Context, courseID, userID uuid.UUID) error {
	return r.db.WithContext(ctx).Exec(`
		INSERT INTO course_intake_subscriptions (id, course_id, user_id, created_at)
		VALUES (gen_random_uuid(), ?, ?, now())
		ON CONFLICT (course_id, user_id) DO UPDATE SET notified_at = NULL`, courseID, userID).Error
}

// Unsubscribe xoá dòng (không có dòng cũng không lỗi).
func (r *CourseIntakeRepository) Unsubscribe(ctx context.Context, courseID, userID uuid.UUID) error {
	return r.db.WithContext(ctx).Where("course_id = ? AND user_id = ?", courseID, userID).
		Delete(&model.CourseIntakeSubscription{}).Error
}

// CountPending: số học viên đang chờ khai giảng của khoá.
func (r *CourseIntakeRepository) CountPending(ctx context.Context, courseID uuid.UUID) (int, error) {
	var n int64
	err := r.pendingScope(ctx, courseID).Count(&n).Error
	return int(n), err
}

// ClaimPending đánh dấu notified_at = at cho MỌI dòng còn chờ của khoá trong MỘT câu lệnh nguyên tử và trả user_id đã giành được.
// Hai lần kích hoạt chạy đồng thời không bao giờ cùng giành một dòng nên không báo trùng.
func (r *CourseIntakeRepository) ClaimPending(ctx context.Context, courseID uuid.UUID, at time.Time) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`
		UPDATE course_intake_subscriptions SET notified_at = ?
		WHERE course_id = ? AND notified_at IS NULL
		RETURNING user_id`, at, courseID).Scan(&ids).Error
	return ids, err
}

// ReleaseClaim trả các dòng vừa giành về trạng thái chờ khi việc gửi thông báo thất bại (lần mở lớp sau sẽ báo lại).
func (r *CourseIntakeRepository) ReleaseClaim(ctx context.Context, courseID uuid.UUID, userIDs []uuid.UUID, at time.Time) error {
	if len(userIDs) == 0 {
		return nil
	}
	return r.db.WithContext(ctx).Model(&model.CourseIntakeSubscription{}).
		Where("course_id = ? AND user_id IN ? AND notified_at = ?", courseID, userIDs, at).
		Update("notified_at", nil).Error
}

// IsEnrolled: người dùng đang có ghi danh (chưa xoá mềm) vào khoá.
func (r *CourseIntakeRepository) IsEnrolled(ctx context.Context, courseID, userID uuid.UUID) (bool, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Enrollment{}).
		Where("course_id = ? AND user_id = ?", courseID, userID).Limit(1).Count(&n).Error
	return n > 0, err
}
