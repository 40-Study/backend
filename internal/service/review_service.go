package service

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

type ReviewServiceInterface interface {
	CreateReview(ctx context.Context, userID, courseID uuid.UUID, req dto.CreateReviewDTO) (*dto.ReviewResponseDTO, error)
	GetReviewsByCourse(ctx context.Context, courseID uuid.UUID, userID *uuid.UUID, page, pageSize int) (*dto.ReviewListDTO, error)
	UpdateReview(ctx context.Context, reviewID, userID uuid.UUID, req dto.UpdateReviewDTO) (*dto.ReviewResponseDTO, error)
	DeleteReview(ctx context.Context, reviewID, userID uuid.UUID) error
	ReactToReview(ctx context.Context, reviewID, userID uuid.UUID, req dto.CreateReviewReactionDTO) error
	RemoveReaction(ctx context.Context, reviewID, userID uuid.UUID) error
}

type ReviewService struct {
	repo           repository.ReviewRepositoryInterface
	courseRepo     repository.CourseRepositoryInterface
	enrollmentRepo repository.EnrollmentRepositoryInterface
	redis          *redis.Client
	// authorDisplays: cài đặt hiển thị tên của người đánh giá (author_privacy.go). nil = chưa nối, hiện tên thật.
	authorDisplays AuthorDisplayReader
}

// SetAuthorDisplayReader nối cài đặt hiển thị tên của người đánh giá (cùng luật bảng xếp hạng).
func (s *ReviewService) SetAuthorDisplayReader(r AuthorDisplayReader) { s.authorDisplays = r }

func NewReviewService(repo repository.ReviewRepositoryInterface, courseRepo repository.CourseRepositoryInterface, enrollmentRepo repository.EnrollmentRepositoryInterface, redis *redis.Client) *ReviewService {
	return &ReviewService{repo: repo, courseRepo: courseRepo, enrollmentRepo: enrollmentRepo, redis: redis}
}

// ErrReviewNotEnrolled (S6): chỉ học viên ĐANG ghi danh hoặc đã hoàn thành khoá mới được đánh giá.
// Trước đây chỉ cần đăng nhập nên ai cũng chấm sao được khoá chưa từng học (và đơn đã hoàn tiền vẫn
// giữ được đánh giá): làm sai điểm trung bình hiển thị công khai. Hoàn tiền soft-delete enrollment
// (admin_order_service.go: revokeEnrollmentsForRefund) nên "đã hoàn tiền" tự rơi vào nhánh này.
var ErrReviewNotEnrolled = apperr.ForbiddenCode("NOT_ENROLLED", "Bạn cần đăng ký khoá học này mới đánh giá được")

// ErrReviewOwnCourse: giảng viên (chủ khoá) không được đánh giá khoá của chính mình.
var ErrReviewOwnCourse = apperr.ForbiddenCode("OWN_COURSE", "Bạn không thể đánh giá khoá học của chính mình")

// recomputeCourseRatingStats (H6) tính lại average_rating/total_reviews thật từ
// bảng reviews rồi ghi vào courses, gọi sau mỗi lần tạo/xoá review để 2 cột này
// không còn đứng yên từ lúc seed (derived-field drift). Lỗi chỉ log, không chặn
// request review chính — đây là số liệu hiển thị phụ, không phải nguồn sự thật.
func (s *ReviewService) recomputeCourseRatingStats(ctx context.Context, courseID uuid.UUID) {
	if s.courseRepo == nil {
		return
	}
	avg, err := s.repo.GetAverageRating(ctx, courseID)
	if err != nil {
		log.Printf("[WARN] recomputeCourseRatingStats: failed to get average rating for course %s: %v", courseID, err)
		return
	}
	counts, err := s.repo.GetRatingCounts(ctx, courseID)
	if err != nil {
		log.Printf("[WARN] recomputeCourseRatingStats: failed to get rating counts for course %s: %v", courseID, err)
		return
	}
	var total int64
	for _, c := range counts {
		total += c
	}
	if err := s.courseRepo.UpdateRatingStats(ctx, courseID, decimal.NewFromFloat(avg), total); err != nil {
		log.Printf("[WARN] recomputeCourseRatingStats: failed to update course %s: %v", courseID, err)
	}
}

const (
	reviewRatingCachePrefix = "course_rating:"
	reviewCacheTTL          = 15 * time.Minute
)

func (s *ReviewService) invalidateRatingCache(ctx context.Context, courseID uuid.UUID) {
	if s.redis != nil {
		s.redis.Del(ctx, reviewRatingCachePrefix+courseID.String())
	}
}

func (s *ReviewService) CreateReview(ctx context.Context, userID, courseID uuid.UUID, req dto.CreateReviewDTO) (*dto.ReviewResponseDTO, error) {
	// Lane P (câu hỏi mở 4 của rà soát phân quyền): chủ khoá tự ghi danh khoá miễn phí của mình rồi
	// tự chấm 5 sao làm sai điểm trung bình công khai — không được đánh giá khoá của chính mình. Kiểm TRƯỚC ghi danh để
	// chủ khoá luôn nhận OWN_COURSE (dù có tự ghi danh hay không), không lẫn với NOT_ENROLLED của học viên.
	if s.courseRepo != nil {
		course, err := s.courseRepo.GetByID(ctx, courseID)
		if err != nil {
			return nil, err
		}
		if course != nil && course.InstructorID == userID {
			return nil, ErrReviewOwnCourse
		}
	}
	// S6: phải có ghi danh còn hiệu lực (chưa bị xoá mềm do huỷ/hoàn tiền) — đang học hoặc đã hoàn thành.
	// Lỗi hạ tầng trả nguyên để không biến sự cố DB thành "chưa ghi danh".
	enrollment, err := s.enrollmentRepo.GetByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return nil, err
	}
	if enrollment == nil {
		return nil, ErrReviewNotEnrolled
	}

	// Check if already reviewed
	existing, err := s.repo.GetReviewByUserAndCourse(ctx, userID, courseID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, apperr.Conflict("you have already reviewed this course")
	}

	review := &model.Review{
		UserID:   userID,
		CourseID: courseID,
		Rating:   req.Rating,
	}
	if req.Comment != "" {
		review.Comment = &req.Comment
	}

	if err := s.repo.CreateReview(ctx, review); err != nil {
		// Hai request đồng thời cùng qua bước kiểm "đã đánh giá": chỉ mục duy nhất (user_id, course_id)
		// chặn dòng thứ hai — trả 409 thay vì 500.
		if isDuplicateKey(err) {
			return nil, apperr.Conflict("you have already reviewed this course")
		}
		return nil, err
	}

	s.invalidateRatingCache(ctx, courseID)
	s.recomputeCourseRatingStats(ctx, courseID)

	loaded, _ := s.repo.GetReviewByID(ctx, review.ID)
	if loaded != nil {
		return s.mapReviewToDTO(loaded, 0, nil, revealAuthor), nil
	}
	return s.mapReviewToDTO(review, 0, nil, revealAuthor), nil
}

func (s *ReviewService) GetReviewsByCourse(ctx context.Context, courseID uuid.UUID, userID *uuid.UUID, page, pageSize int) (*dto.ReviewListDTO, error) {
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, 10, 50)

	reviews, total, err := s.repo.GetReviewsByCourseID(ctx, courseID, page, pageSize)
	if err != nil {
		return nil, err
	}

	// Get rating stats (cached)
	avgRating, ratingCounts, err := s.getCachedRatingStats(ctx, courseID)
	if err != nil {
		return nil, err
	}

	// Get user reactions
	var userReactions map[uuid.UUID]string
	if userID != nil && len(reviews) > 0 {
		reviewIDs := make([]uuid.UUID, len(reviews))
		for i, r := range reviews {
			reviewIDs[i] = r.ID
		}
		userReactions, _ = s.repo.GetUserReactions(ctx, *userID, reviewIDs)
	}

	authorIDs := make([]uuid.UUID, len(reviews))
	for i, r := range reviews {
		authorIDs[i] = r.UserID
	}
	present, err := newAuthorPresenter(ctx, s.authorDisplays, authorIDs)
	if err != nil {
		return nil, err
	}
	data := make([]dto.ReviewResponseDTO, len(reviews))
	for i, r := range reviews {
		helpfulCount, _ := s.repo.GetHelpfulCount(ctx, r.ID)
		var reaction *string
		if userReactions != nil {
			if rt, ok := userReactions[r.ID]; ok {
				reaction = &rt
			}
		}
		data[i] = *s.mapReviewToDTO(&r, helpfulCount, reaction, present)
	}

	return &dto.ReviewListDTO{
		Data:          data,
		Total:         total,
		Page:          page,
		PageSize:      pageSize,
		AverageRating: avgRating,
		RatingCounts:  ratingCounts,
	}, nil
}

func (s *ReviewService) getCachedRatingStats(ctx context.Context, courseID uuid.UUID) (float64, map[int]int64, error) {
	cacheKey := reviewRatingCachePrefix + courseID.String()

	if s.redis != nil {
		cached, err := s.redis.Get(ctx, cacheKey).Result()
		if err == nil {
			var stats struct {
				Avg    float64          `json:"avg"`
				Counts map[int]int64    `json:"counts"`
			}
			if json.Unmarshal([]byte(cached), &stats) == nil {
				return stats.Avg, stats.Counts, nil
			}
		}
	}

	avg, err := s.repo.GetAverageRating(ctx, courseID)
	if err != nil {
		return 0, nil, err
	}

	counts, err := s.repo.GetRatingCounts(ctx, courseID)
	if err != nil {
		return 0, nil, err
	}

	// Cache
	if s.redis != nil {
		stats := struct {
			Avg    float64       `json:"avg"`
			Counts map[int]int64 `json:"counts"`
		}{Avg: avg, Counts: counts}
		if data, err := json.Marshal(stats); err == nil {
			s.redis.Set(ctx, cacheKey, data, reviewCacheTTL)
		}
	}

	return avg, counts, nil
}

func (s *ReviewService) UpdateReview(ctx context.Context, reviewID, userID uuid.UUID, req dto.UpdateReviewDTO) (*dto.ReviewResponseDTO, error) {
	review, err := s.repo.GetReviewByID(ctx, reviewID)
	if err != nil || review == nil {
		return nil, apperr.NotFound("review not found")
	}
	if review.UserID != userID {
		return nil, apperr.Forbidden("forbidden: not the owner")
	}

	if req.Rating != nil {
		review.Rating = *req.Rating
	}
	if req.Comment != nil {
		review.Comment = req.Comment
	}

	if err := s.repo.UpdateReview(ctx, review); err != nil {
		return nil, err
	}

	s.invalidateRatingCache(ctx, review.CourseID)
	s.recomputeCourseRatingStats(ctx, review.CourseID)

	helpfulCount, _ := s.repo.GetHelpfulCount(ctx, reviewID)
	return s.mapReviewToDTO(review, helpfulCount, nil, revealAuthor), nil
}

func (s *ReviewService) DeleteReview(ctx context.Context, reviewID, userID uuid.UUID) error {
	review, err := s.repo.GetReviewByID(ctx, reviewID)
	if err != nil || review == nil {
		return apperr.NotFound("review not found")
	}
	if review.UserID != userID {
		return apperr.Forbidden("forbidden: not the owner")
	}

	courseID := review.CourseID
	if err := s.repo.DeleteReview(ctx, reviewID); err != nil {
		return err
	}

	s.invalidateRatingCache(ctx, courseID)
	s.recomputeCourseRatingStats(ctx, courseID)
	return nil
}

func (s *ReviewService) ReactToReview(ctx context.Context, reviewID, userID uuid.UUID, req dto.CreateReviewReactionDTO) error {
	existing, _ := s.repo.GetReaction(ctx, reviewID, userID)
	if existing != nil {
		// Replace reaction
		s.repo.DeleteReaction(ctx, reviewID, userID)
	}

	reaction := &model.ReviewReaction{
		ReviewID:     reviewID,
		UserID:       userID,
		ReactionType: req.ReactionType,
	}
	return s.repo.CreateReaction(ctx, reaction)
}

func (s *ReviewService) RemoveReaction(ctx context.Context, reviewID, userID uuid.UUID) error {
	return s.repo.DeleteReaction(ctx, reviewID, userID)
}

// ============================================================================
// MAPPERS
// ============================================================================

// mapReviewToDTO: tên/id/avatar người đánh giá đi qua present (luật hiển thị tên của tác giả theo người xem).
func (s *ReviewService) mapReviewToDTO(r *model.Review, helpfulCount int, userReaction *string, present authorPresenter) *dto.ReviewResponseDTO {
	author := present(r.UserID, r.User)

	return &dto.ReviewResponseDTO{
		ID:           r.ID,
		UserID:       author.ID,
		UserName:     author.Name,
		AvatarURL:    author.Avatar,
		CourseID:     r.CourseID,
		Rating:       r.Rating,
		Comment:      r.Comment,
		CreatedAt:    r.CreatedAt,
		UpdatedAt:    r.UpdatedAt,
		HelpfulCount: helpfulCount,
		UserReaction: userReaction,
	}
}
