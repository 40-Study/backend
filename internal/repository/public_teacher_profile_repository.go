package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// maxPublicTeacherCourses chặn số khoá trả về ở trang giảng viên công khai (thống kê vẫn tính trên MỌI khoá published).
const maxPublicTeacherCourses = 100

// PublicTeacherCourseStats: tổng hợp trên các khoá published của một giảng viên. RatingPoints = Σ(average_rating × total_reviews),
// để rating trung bình có trọng số theo số đánh giá được tính ở tầng service (không lưu cột dẫn xuất).
type PublicTeacherCourseStats struct {
	CourseCount  int64
	StudentCount int64
	ReviewCount  int64
	RatingPoints decimal.Decimal
}

type PublicTeacherProfileRepositoryInterface interface {
	// GetTeacher: user đang hoạt động, chưa xoá, đang giữ vai trò TEACHER còn hiệu lực; nil khi không phải.
	GetTeacher(ctx context.Context, id uuid.UUID) (*model.User, error)
	// GetApprovedProfile: hồ sơ giảng viên đã duyệt; nil khi chưa có hoặc chưa/không được duyệt.
	GetApprovedProfile(ctx context.Context, userID uuid.UUID) (*model.TeacherProfile, error)
	// ProfileVisibility: user_preferences.profile_visibility; chưa có dòng cài đặt = "public" (mặc định của cột).
	ProfileVisibility(ctx context.Context, userID uuid.UUID) (string, error)
	PublishedCourseStats(ctx context.Context, instructorID uuid.UUID) (PublicTeacherCourseStats, error)
	ListPublishedCourses(ctx context.Context, instructorID uuid.UUID) ([]model.Course, error)
}

type PublicTeacherProfileRepository struct {
	db *gorm.DB
}

func NewPublicTeacherProfileRepository(db *gorm.DB) *PublicTeacherProfileRepository {
	return &PublicTeacherProfileRepository{db: db}
}

func (r *PublicTeacherProfileRepository) GetTeacher(ctx context.Context, id uuid.UUID) (*model.User, error) {
	var user model.User
	err := r.db.WithContext(ctx).
		Where("users.id = ? AND users.is_active = ?", id, true).
		Where(`EXISTS (
			SELECT 1 FROM user_system_roles usr
			JOIN system_roles sr ON sr.id = usr.system_role_id AND sr.deleted_at IS NULL
			WHERE usr.user_id = users.id AND usr.deleted_at IS NULL AND usr.status = ? AND sr.name = ?)`,
			model.UserSystemRoleStatusActive, "TEACHER").
		First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &user, err
}

func (r *PublicTeacherProfileRepository) GetApprovedProfile(ctx context.Context, userID uuid.UUID) (*model.TeacherProfile, error) {
	var p model.TeacherProfile
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND approval_status = ?", userID, model.TeacherApprovalApproved).
		First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &p, err
}

func (r *PublicTeacherProfileRepository) ProfileVisibility(ctx context.Context, userID uuid.UUID) (string, error) {
	var pref model.UserPreference
	err := r.db.WithContext(ctx).Select("profile_visibility").Where("user_id = ?", userID).First(&pref).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && pref.ProfileVisibility == "") {
		return "public", nil
	}
	return pref.ProfileVisibility, err
}

func (r *PublicTeacherProfileRepository) PublishedCourseStats(ctx context.Context, instructorID uuid.UUID) (PublicTeacherCourseStats, error) {
	var s PublicTeacherCourseStats
	err := r.db.WithContext(ctx).Model(&model.Course{}).
		Select(`COUNT(*) AS course_count,
			COALESCE(SUM(total_reviews), 0) AS review_count,
			COALESCE(SUM(average_rating * total_reviews), 0) AS rating_points`).
		Where("instructor_id = ? AND status = ?", instructorID, model.CourseStatusPublished).
		Scan(&s).Error
	if err != nil {
		return s, err
	}
	// QA-B-19: "số học viên" là số NGƯỜI, không phải tổng lượt ghi danh. Trước đây SUM(total_students) đếm một người học
	// 2 khoá thành 2 (trang hồ sơ ghi 4 học viên khi thực tế 2 người). Đếm DISTINCT user trên ghi danh còn hiệu lực
	// (chưa xoá mềm) của đúng các khoá published chưa xoá — cùng tập khoá với course_count ở trên.
	err = r.db.WithContext(ctx).Model(&model.Enrollment{}).
		Joins("JOIN courses ON courses.id = enrollments.course_id AND courses.deleted_at IS NULL").
		Where("courses.instructor_id = ? AND courses.status = ?", instructorID, model.CourseStatusPublished).
		Distinct("enrollments.user_id").
		Count(&s.StudentCount).Error
	return s, err
}

func (r *PublicTeacherProfileRepository) ListPublishedCourses(ctx context.Context, instructorID uuid.UUID) ([]model.Course, error) {
	var courses []model.Course
	err := r.db.WithContext(ctx).
		Where("instructor_id = ? AND status = ?", instructorID, model.CourseStatusPublished).
		// Phí sàn: giảng viên hết hạn thì khoá ẩn khỏi trang công khai (như cửa hàng).
		Where("NOT " + CourseOfLockedPartnerSQL).
		Order("published_at DESC NULLS LAST, created_at DESC").
		Limit(maxPublicTeacherCourses).
		Find(&courses).Error
	return courses, err
}
