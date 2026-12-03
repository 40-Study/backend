package service

import (
	"context"
	"math"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// teacherReviewPageSizeMax: trần page_size của danh sách đánh giá giảng viên (cùng trần với đánh giá theo khoá).
const (
	teacherReviewPageSizeDefault = 10
	teacherReviewPageSizeMax     = 50
)

// teacherLookup: tra giảng viên đang hoạt động (PublicTeacherProfileRepository cài đặt) — cùng điều kiện 404 với
// trang giảng viên công khai.
type teacherLookup interface {
	GetTeacher(ctx context.Context, id uuid.UUID) (*model.User, error)
}

// TeacherReviewService: GET /teachers/:id/reviews — gộp đánh giá các khoá published mà user đó là giảng viên.
type TeacherReviewService struct {
	teachers teacherLookup
	repo     *repository.TeacherReviewRepository
	// reviews: dùng chung cách trình bày tác giả của đánh giá theo khoá (mapReviewToDTO + cài đặt hiển thị tên
	// authorDisplays), để hai danh sách không lệch nhau.
	reviews *ReviewService
}

func NewTeacherReviewService(teachers teacherLookup, repo *repository.TeacherReviewRepository, reviews *ReviewService) *TeacherReviewService {
	return &TeacherReviewService{teachers: teachers, repo: repo, reviews: reviews}
}

func (s *TeacherReviewService) List(ctx context.Context, teacherID uuid.UUID, page, pageSize int) (*dto.TeacherReviewListDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, teacherReviewPageSizeDefault, teacherReviewPageSizeMax)
	teacher, err := s.teachers.GetTeacher(ctx, teacherID)
	if err != nil {
		return nil, err
	}
	if teacher == nil {
		return nil, ErrTeacherPublicProfileNotFound
	}

	summary, err := s.repo.Summary(ctx, teacherID)
	if err != nil {
		return nil, err
	}
	out := &dto.TeacherReviewListDTO{
		Data: []dto.TeacherReviewDTO{}, Total: summary.Total, Page: page, PageSize: pageSize,
		AverageRating: math.Round(summary.Average*100) / 100,
	}
	if summary.Total == 0 {
		return out, nil
	}

	reviews, err := s.repo.List(ctx, teacherID, page, pageSize)
	if err != nil {
		return nil, err
	}
	ids, authorIDs := make([]uuid.UUID, len(reviews)), make([]uuid.UUID, len(reviews))
	for i, r := range reviews {
		ids[i], authorIDs[i] = r.ID, r.UserID
	}
	helpful, err := s.repo.HelpfulCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	// Tên tác giả theo cài đặt hiển thị của từng người và người xem trong ctx (WithAuthorViewer), như đánh giá theo khoá.
	present, err := newAuthorPresenter(ctx, s.reviews.authorDisplays, authorIDs)
	if err != nil {
		return nil, err
	}
	for i := range reviews {
		r := &reviews[i]
		out.Data = append(out.Data, dto.TeacherReviewDTO{
			ReviewResponseDTO: *s.reviews.mapReviewToDTO(r, helpful[r.ID], nil, present),
			Course:            dto.TeacherReviewCourseDTO{ID: r.Course.ID, Title: r.Course.Title, Slug: r.Course.Slug},
		})
	}
	return out, nil
}
