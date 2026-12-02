package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// ContentSearchRepository tìm bài học và quiz theo từ khoá (không phân biệt hoa/thường và dấu tiếng Việt, cùng cơ chế
// với tìm khoá học ở GET /courses?keyword=). CHỈ trong khoá PUBLISHED chưa xoá: bài/quiz của khoá nháp, chờ duyệt,
// bị từ chối, lưu trữ hay đã xoá không bao giờ lọt ra. Chỉ đọc cột tiêu đề/mô tả, không đụng câu hỏi hay đáp án.
type ContentSearchRepository struct {
	db *gorm.DB
}

func NewContentSearchRepository(db *gorm.DB) *ContentSearchRepository {
	return &ContentSearchRepository{db: db}
}

// LessonSearchRow / QuizSearchRow: một dòng kết quả kèm khoá học chứa nó.
type LessonSearchRow struct {
	LessonID        uuid.UUID
	Title           string
	Description     *string
	IsPreview       bool
	SectionID       uuid.UUID
	SectionTitle    string
	CourseID        uuid.UUID
	CourseSlug      string
	CourseTitle     string
	CourseThumbnail *string
}

type QuizSearchRow struct {
	QuizID          uuid.UUID
	Title           string
	Description     *string
	LessonID        *uuid.UUID
	CourseID        uuid.UUID
	CourseSlug      string
	CourseTitle     string
	CourseThumbnail *string
}

const searchCourseColumns = "courses.id AS course_id, courses.slug AS course_slug, courses.title AS course_title, courses.thumbnail_url AS course_thumbnail"

func (r *ContentSearchRepository) SearchLessons(ctx context.Context, keyword string, page, pageSize int) ([]LessonSearchRow, int64, error) {
	q := r.db.WithContext(ctx).Table("lessons").
		Joins("JOIN sections ON sections.id = lessons.section_id AND sections.deleted_at IS NULL").
		Joins("JOIN courses ON courses.id = sections.course_id AND courses.deleted_at IS NULL AND courses.status = ?", model.CourseStatusPublished).
		Where("NOT " + CourseOfLockedPartnerSQL)
	q = utils.ApplyAccentInsensitiveKeywordSearch(q, keyword, "lessons.title", "lessons.description")

	var total int64
	if err := q.Count(&total).Error; err != nil || total == 0 {
		return nil, total, err
	}
	var rows []LessonSearchRow
	err := q.Select("lessons.id AS lesson_id, lessons.title, lessons.description, lessons.is_preview, " +
		"sections.id AS section_id, sections.title AS section_title, " + searchCourseColumns).
		Order("courses.title, courses.id, sections.display_order, lessons.display_order, lessons.id").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&rows).Error
	return rows, total, err
}

// SearchQuizzes: quiz gắn vào bài học thì khoá là khoá của bài đó (bài/chương đã xoá thì loại); quiz gắn thẳng vào
// khoá thì dùng course_id. Quiz của buổi livestream (session_id) hay không gắn khoá nào (vd chỉ dùng cho cuộc thi)
// không thuộc khoá published nào nên bị loại.
func (r *ContentSearchRepository) SearchQuizzes(ctx context.Context, keyword string, page, pageSize int) ([]QuizSearchRow, int64, error) {
	q := r.db.WithContext(ctx).Table("quizzes").
		Joins("LEFT JOIN lessons ON lessons.id = quizzes.lesson_id").
		Joins("LEFT JOIN sections ON sections.id = lessons.section_id AND sections.deleted_at IS NULL").
		Joins(`JOIN courses ON courses.id = CASE WHEN quizzes.lesson_id IS NOT NULL THEN sections.course_id ELSE quizzes.course_id END
			AND courses.deleted_at IS NULL AND courses.status = ?`, model.CourseStatusPublished).
		Where("quizzes.deleted_at IS NULL AND quizzes.session_id IS NULL").
		Where("NOT " + CourseOfLockedPartnerSQL)
	q = utils.ApplyAccentInsensitiveKeywordSearch(q, keyword, "quizzes.title", "quizzes.description")

	var total int64
	if err := q.Count(&total).Error; err != nil || total == 0 {
		return nil, total, err
	}
	var rows []QuizSearchRow
	err := q.Select("quizzes.id AS quiz_id, quizzes.title, quizzes.description, quizzes.lesson_id, " + searchCourseColumns).
		Order("courses.title, courses.id, quizzes.title, quizzes.id").
		Offset((page - 1) * pageSize).Limit(pageSize).
		Scan(&rows).Error
	return rows, total, err
}
