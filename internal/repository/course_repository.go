package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

type CourseRepositoryInterface interface {
	Exists(ctx context.Context, id uuid.UUID) (bool, error)
	// CountLiveClasses: số lớp chưa lưu trữ (draft, active) và chưa xoá của khoá; lớp đã lưu trữ không tính.
	CountLiveClasses(ctx context.Context, courseID uuid.UUID) (int64, error)
	Create(ctx context.Context, course *model.Course) error
	GetAll(ctx context.Context, params CourseFilterDBParams) ([]model.Course, int64, error)
	GetByID(ctx context.Context, id uuid.UUID) (*model.Course, error)
	GetDetailByID(ctx context.Context, id uuid.UUID) (*model.Course, error)
	GetDetailBySlug(ctx context.Context, slug string) (*model.Course, error)
	Update(ctx context.Context, course *model.Course) error
	Delete(ctx context.Context, id uuid.UUID) error
	ReplaceTags(ctx context.Context, course *model.Course, tags []model.Tag) error
	SlugExists(ctx context.Context, slug string) (bool, error)
	// UpdateRatingStats (H6): ghi lại average_rating/total_reviews đã tính thật từ
	// bảng reviews — method mới, KHÔNG sửa method cũ. Dùng bởi ReviewService sau
	// khi tạo/xoá review để tránh derived-field drift (courses.average_rating từng
	// chỉ được seeder ghi, không service nào cập nhật).
	UpdateRatingStats(ctx context.Context, courseID uuid.UUID, avgRating decimal.Decimal, totalReviews int64) error
	// IncrementTotalStudents (C-06 audit 260909): cộng/trừ courses.total_students bằng
	// gorm.Expr (không đọc-sửa-ghi) khi enroll/unenroll — method mới, KHÔNG sửa method cũ.
	IncrementTotalStudents(ctx context.Context, courseID uuid.UUID, delta int) error
	// RecalculateLessonStats (P2 QA 260927 teacher): ghi lại total_lessons/total_duration_minutes
	// thật từ bảng lessons — 2 cột đã có sẵn trên courses (không thêm cột mới) nhưng trước bản vá
	// này không nơi nào cập nhật sau khi tạo, nên khoá có nội dung thật vẫn hiện 0 bài/0 phút.
	RecalculateLessonStats(ctx context.Context, courseID uuid.UUID) error
}

// Giá trị lọc duyệt nội bộ (CourseFilterDBParams.OrgApproval).
const (
	OrgApprovalPending  = "pending"
	OrgApprovalApproved = "approved"
)

type CourseFilterDBParams struct {
	CategoryID   *uuid.UUID
	InstructorID *uuid.UUID
	// OrganizationID: chỉ khoá của tổ chức này (danh sách khoá của tổ chức).
	OrganizationID *uuid.UUID
	// OrgApproval: "pending" = đang chờ tổ chức duyệt nội bộ; "approved" = tổ chức đã duyệt, đang chờ admin hệ thống.
	OrgApproval string
	Level       string
	Status      string
	Keyword     string
	IsFree      *bool
	IsFeatured  *bool
	MinPrice    *float64
	MaxPrice    *float64
	TagIDs      []uuid.UUID
	// HideLockedPartners: bỏ khoá của giảng viên đang hết hạn phí sàn (cửa hàng công khai).
	HideLockedPartners bool
	Page               int
	PageSize           int
}

// ErrCourseHasEnrollments — xem service.ErrCourseHasEnrollments.
var ErrCourseHasEnrollments = errors.New("Khoá học đã có học viên ghi danh nên không thể xoá. Hãy chọn \"Lưu trữ\" để ngừng bán khoá này.")

type CourseRepository struct {
	db *gorm.DB
}

func NewCourseRepository(db *gorm.DB) *CourseRepository {
	return &CourseRepository{db: db}
}

func (r *CourseRepository) Exists(ctx context.Context, id uuid.UUID) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.Course{}).Where("id = ?", id).Count(&count).Error
	return count > 0, err
}

func (r *CourseRepository) CountLiveClasses(ctx context.Context, courseID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Class{}).
		Where("course_id = ? AND status <> ?", courseID, "archived").Count(&n).Error
	return n, err
}

func (r *CourseRepository) Create(ctx context.Context, course *model.Course) error {
	return r.db.WithContext(ctx).Create(course).Error
}

func (r *CourseRepository) GetAll(ctx context.Context, params CourseFilterDBParams) ([]model.Course, int64, error) {
	var courses []model.Course
	var total int64

	query := r.db.WithContext(ctx).Model(&model.Course{})

	if params.CategoryID != nil {
		query = query.Where("category_id = ?", *params.CategoryID)
	}
	if params.InstructorID != nil {
		query = query.Where("instructor_id = ?", *params.InstructorID)
	}
	if params.OrganizationID != nil {
		query = query.Where("courses.organization_id = ?", *params.OrganizationID)
	}
	switch params.OrgApproval {
	case OrgApprovalPending:
		query = query.Where("courses.status = ? AND courses.organization_id IS NOT NULL AND courses.org_approved_at IS NULL", model.CourseStatusPendingReview)
	case OrgApprovalApproved:
		query = query.Where("courses.status = ? AND courses.org_approved_at IS NOT NULL", model.CourseStatusPendingReview)
	}
	if params.Level != "" {
		query = query.Where("level = ?", params.Level)
	}
	if params.Status != "" {
		query = query.Where("status = ?", params.Status)
	}
	if params.IsFree != nil {
		query = query.Where("is_free = ?", *params.IsFree)
	}
	if params.IsFeatured != nil {
		query = query.Where("is_featured = ?", *params.IsFeatured)
	}
	if params.MinPrice != nil {
		query = query.Where("price >= ?", *params.MinPrice)
	}
	if params.MaxPrice != nil {
		query = query.Where("price <= ?", *params.MaxPrice)
	}
	if len(params.TagIDs) > 0 {
		query = query.Joins("JOIN course_tags ON course_tags.course_id = courses.id").
			Where("course_tags.tag_id IN ?", params.TagIDs)
	}
	if params.HideLockedPartners {
		query = query.Where("NOT " + CourseOfLockedPartnerSQL)
	}
	query = utils.ApplyAccentInsensitiveKeywordSearch(query, params.Keyword, "courses.title", "courses.short_description")

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := utils.ApplyPagination(query, params.Page, params.PageSize).
		Preload("Instructor").
		Preload("Category").
		Preload("Tags").
		Order("courses.created_at DESC").
		Find(&courses).Error; err != nil {
		return nil, 0, err
	}

	return courses, total, nil
}

func (r *CourseRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Course, error) {
	var course model.Course
	err := r.db.WithContext(ctx).
		Preload("Category").
		Preload("Tags").
		Preload("Instructor").
		Where("id = ?", id).
		First(&course).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &course, nil
}

func (r *CourseRepository) GetDetailByID(ctx context.Context, id uuid.UUID) (*model.Course, error) {
	var course model.Course
	err := r.db.WithContext(ctx).
		Preload("Category").
		Preload("Tags").
		Preload("Instructor").
		Preload("Sections", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		Preload("Sections.Lessons", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		Preload("Sections.Lessons.Contents", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		Where("id = ?", id).
		First(&course).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &course, nil
}

// GetDetailBySlug retrieves a course with all relations by its URL slug, mọi trạng thái: caller PHẢI tự quyết ai được xem
// (smoke QA2 13/10: người đã ghi danh vẫn học được khoá archived nên không thể lọc cứng published ở đây).
func (r *CourseRepository) GetDetailBySlug(ctx context.Context, slug string) (*model.Course, error) {
	var course model.Course
	err := r.db.WithContext(ctx).
		Preload("Category").
		Preload("Tags").
		Preload("Instructor").
		Preload("Sections", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		Preload("Sections.Lessons", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		Preload("Sections.Lessons.Contents", func(db *gorm.DB) *gorm.DB {
			return db.Order("display_order ASC")
		}).
		Where("slug = ?", slug).
		First(&course).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &course, nil
}

func (r *CourseRepository) Update(ctx context.Context, course *model.Course) error {
	return r.db.WithContext(ctx).Save(course).Error
}

// Delete xoá mềm khoá học KÈM cả cây con trong MỘT transaction (QA2 Q2-01): trước đây chỉ courses.deleted_at
// được đặt nên chương và quiz của khoá vẫn "sống" — danh sách quiz của giảng viên vẫn hiện chúng.
//   - sections: xoá mềm. lessons / lesson_contents không có cột deleted_at (xoá bài là xoá thật, xem
//     LessonRepository.Delete) nên được ẩn đúng như xoá chương lẻ: mọi đường truy cập đi qua
//     sections.deleted_at IS NULL (GetCourseIDByLessonID, RecalculateLessonStats...).
//   - quizzes: xoá mềm quiz cấp khoá (course_id) và quiz gắn vào bài của khoá (lesson_id).
//   - lesson_contents loại quiz trỏ vào các quiz đó bị gỡ, giống QuizRepository.DeleteQuiz, để không còn
//     dòng nội dung trỏ vào quiz đã xoá.
//
// Khoá còn ghi danh hoạt động (enrollments chưa xoá mềm) bị từ chối bằng ErrCourseHasEnrollments, không ghi gì.
func (r *CourseRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Review M2 (quyết định chủ dự án): khoá còn ghi danh hoạt động không xoá được. Khoá dòng khoá học rồi đếm
		// trong cùng transaction với phần cascade, để việc kiểm và việc xoá không tách rời nhau.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&model.Course{}, "id = ?", id).Error; err != nil {
			return err
		}
		var enrolled int64
		if err := tx.Model(&model.Enrollment{}).Where("course_id = ?", id).Count(&enrolled).Error; err != nil {
			return err
		}
		if enrolled > 0 {
			return ErrCourseHasEnrollments
		}
		lessonIDs := tx.Table("lessons").Select("lessons.id").
			Joins("JOIN sections ON sections.id = lessons.section_id").
			Where("sections.course_id = ?", id)
		courseQuizIDs := tx.Model(&model.Quiz{}).Select("id").
			Where("course_id = ? OR lesson_id IN (?)", id, lessonIDs)

		if err := tx.Delete(&model.LessonContent{}, "quiz_id IN (?)", courseQuizIDs).Error; err != nil {
			return err
		}
		if err := tx.Delete(&model.Quiz{}, "id IN (?)", courseQuizIDs).Error; err != nil {
			return err
		}
		if err := tx.Delete(&model.Section{}, "course_id = ?", id).Error; err != nil {
			return err
		}
		return tx.Delete(&model.Course{}, "id = ?", id).Error
	})
}

// SlugExists checks if a course with the given slug already exists
func (r *CourseRepository) SlugExists(ctx context.Context, slug string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&model.Course{}).Where("slug = ?", slug).Count(&count).Error
	return count > 0, err
}

// UpdateRatingStats (H6) ghi average_rating/total_reviews thật từ bảng reviews
// vào courses, thay vì để 2 cột này đứng yên từ lúc seed.
func (r *CourseRepository) UpdateRatingStats(ctx context.Context, courseID uuid.UUID, avgRating decimal.Decimal, totalReviews int64) error {
	return r.db.WithContext(ctx).Model(&model.Course{}).
		Where("id = ?", courseID).
		Updates(map[string]interface{}{
			"average_rating": avgRating,
			"total_reviews":  totalReviews,
		}).Error
}

// IncrementTotalStudents cộng/trừ total_students bằng gorm.Expr (SQL "total_students + ?")
// thay vì đọc-sửa-ghi, tránh lost-update khi nhiều request enroll/unenroll đồng thời.
func (r *CourseRepository) IncrementTotalStudents(ctx context.Context, courseID uuid.UUID, delta int) error {
	return r.db.WithContext(ctx).Model(&model.Course{}).
		Where("id = ?", courseID).
		Update("total_students", gorm.Expr("total_students + ?", delta)).Error
}

// RecalculateLessonStats (P2 QA 260927 teacher): 1 câu UPDATE với subquery tương quan, tính
// thẳng từ bảng lessons (qua sections) — không đọc-sửa-ghi ở tầng Go nên không kẹt race với
// request tạo/xoá bài khác đang chạy song song trên cùng khoá.
// Review đối kháng PR #70 (BLOCKER): thiếu "AND sections.deleted_at IS NULL" khiến bài học của
// chương vừa xoá (SectionRepository.Delete là soft-delete — chỉ set deleted_at, không xoá hàng,
// nên FK OnDelete:CASCADE giữa sections->lessons không bao giờ kích hoạt) vẫn bị đếm, làm
// total_lessons/total_duration_minutes KHÔNG giảm sau khi xoá chương. Áp lại đúng convention đã
// có sẵn ở enrollment_repository.go (GetLessonIDsByCourseID, GetLessonOrderInfoByCourseID,
// CountTotalMandatory — dòng 309-310/343-344/544-545) cho cả 2 subquery. `lessons` không có cột
// deleted_at (model.Lesson không embed soft-delete, LessonRepository.Delete xoá hàng thật) nên
// chỉ cần lọc phía sections.
func (r *CourseRepository) RecalculateLessonStats(ctx context.Context, courseID uuid.UUID) error {
	return r.db.WithContext(ctx).Exec(`
		UPDATE courses SET
			total_lessons = COALESCE((
				SELECT COUNT(*) FROM lessons
				JOIN sections ON sections.id = lessons.section_id
				WHERE sections.course_id = ? AND sections.deleted_at IS NULL
			), 0),
			total_duration_minutes = COALESCE((
				SELECT SUM(lessons.duration_minutes) FROM lessons
				JOIN sections ON sections.id = lessons.section_id
				WHERE sections.course_id = ? AND sections.deleted_at IS NULL
			), 0)
		WHERE id = ?
	`, courseID, courseID, courseID).Error
}

func (r *CourseRepository) ReplaceTags(ctx context.Context, course *model.Course, tags []model.Tag) error {
	err := r.db.WithContext(ctx).Model(course).Association("Tags").Replace(tags)
	if err != nil {
		return err
	}
	return nil
}
