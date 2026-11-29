package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

const (
	recommendedCoursesDefaultLimit = 10
	recommendedCoursesMaxLimit     = 20
)

// GetRecommendedCourses: gợi ý khoá học cho con (#7). Thuật toán luật, KHÔNG dùng AI:
//
//  1. Ứng viên: khoá ĐÃ XUẤT BẢN, chưa xoá, con CHƯA ghi danh (khoá nháp/chờ duyệt/lưu trữ/đã xoá không bao giờ ra).
//  2. Ưu tiên khoá cùng danh mục với các khoá con đang/đã học (qua ghi danh hoặc qua lớp gắn khoá) — tín hiệu sở thích
//     duy nhất có sẵn mà không cần mô hình.
//  3. Trong mỗi nhóm xếp theo số học viên rồi điểm đánh giá (ListRecommendableCourses).
//  4. Chưa đủ `limit` (con chưa học gì, hoặc danh mục ít khoá) thì bù bằng khoá phổ biến nhất còn lại, không trùng.
//
// limit mặc định 10, tối đa 20; giá trị <= 0 dùng mặc định, > 20 cắt về 20.
func (s *ParentChildService) GetRecommendedCourses(ctx context.Context, parentID, childID uuid.UUID, limit int) (*dto.RecommendedCoursesResponseDto, error) {
	if _, err := s.childRelationWithProgress(ctx, parentID, childID); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = recommendedCoursesDefaultLimit
	}
	if limit > recommendedCoursesMaxLimit {
		limit = recommendedCoursesMaxLimit
	}

	categoryIDs, err := s.readRepo.ChildCourseCategoryIDs(ctx, childID)
	if err != nil {
		return nil, fmt.Errorf("failed to get child course categories: %w", err)
	}

	items := make([]dto.RecommendedCourseDto, 0, limit)
	chosen := []uuid.UUID{}
	if len(categoryIDs) > 0 {
		sameCategory, err := s.readRepo.ListRecommendableCourses(ctx, childID, categoryIDs, nil, limit)
		if err != nil {
			return nil, fmt.Errorf("failed to get same-category courses: %w", err)
		}
		for i := range sameCategory {
			items = append(items, recommendedCourse(&sameCategory[i], sameCategoryReason(&sameCategory[i])))
			chosen = append(chosen, sameCategory[i].ID)
		}
	}
	if len(items) < limit {
		popular, err := s.readRepo.ListRecommendableCourses(ctx, childID, nil, chosen, limit-len(items))
		if err != nil {
			return nil, fmt.Errorf("failed to get popular courses: %w", err)
		}
		for i := range popular {
			items = append(items, recommendedCourse(&popular[i], popularReason(&popular[i])))
		}
	}
	return &dto.RecommendedCoursesResponseDto{Items: items}, nil
}

func recommendedCourse(c *model.Course, reason string) dto.RecommendedCourseDto {
	return dto.RecommendedCourseDto{CourseResponseDTO: *courseResponseDTO(c), Reason: reason}
}

func sameCategoryReason(c *model.Course) string {
	if c.Category != nil && c.Category.Name != "" {
		return fmt.Sprintf("Cùng chủ đề %s với khoá con đang học.", c.Category.Name)
	}
	return "Cùng chủ đề với khoá con đang học."
}

func popularReason(c *model.Course) string {
	if c.TotalStudents > 0 {
		return fmt.Sprintf("Khoá học được nhiều học viên chọn (%d học viên).", c.TotalStudents)
	}
	return "Khoá học mới trên 40Study."
}
