package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

const (
	searchPageSizeDefault = 20
	searchPageSizeMax     = 50
	searchKeywordMaxRunes = 100
	searchSnippetMaxRunes = 160
)

// ErrSearchKeywordRequired / ErrSearchKeywordTooLong: từ khoá rỗng (chỉ khoảng trắng) hoặc dài quá 100 ký tự.
var (
	ErrSearchKeywordRequired = apperr.BadRequestCode("ERR_VALIDATION", "Vui lòng nhập từ khoá tìm kiếm.")
	ErrSearchKeywordTooLong  = apperr.BadRequestCode("ERR_VALIDATION", "Từ khoá tìm kiếm tối đa 100 ký tự.")
)

// ContentSearchService: GET /search/lessons và GET /search/quizzes (công khai), bổ sung cho tìm khoá học ở GET /courses.
type ContentSearchService struct {
	repo *repository.ContentSearchRepository
}

func NewContentSearchService(repo *repository.ContentSearchRepository) *ContentSearchService {
	return &ContentSearchService{repo: repo}
}

func (s *ContentSearchService) SearchLessons(ctx context.Context, keyword string, page, pageSize int) (*dto.SearchPageDTO[dto.LessonSearchItemDTO], error) {
	keyword, page, pageSize, err := normalizeSearch(keyword, page, pageSize)
	if err != nil {
		return nil, err
	}
	rows, total, err := s.repo.SearchLessons(ctx, keyword, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := &dto.SearchPageDTO[dto.LessonSearchItemDTO]{Data: make([]dto.LessonSearchItemDTO, 0, len(rows)), Total: total, Page: page, PageSize: pageSize}
	for _, r := range rows {
		out.Data = append(out.Data, dto.LessonSearchItemDTO{
			LessonID: r.LessonID, Title: r.Title, Snippet: searchSnippet(r.Description), IsPreview: r.IsPreview,
			SectionID: r.SectionID, SectionTitle: r.SectionTitle,
			Course: dto.SearchCourseRefDTO{ID: r.CourseID, Slug: r.CourseSlug, Title: r.CourseTitle, ThumbnailURL: r.CourseThumbnail},
		})
	}
	return out, nil
}

func (s *ContentSearchService) SearchQuizzes(ctx context.Context, keyword string, page, pageSize int) (*dto.SearchPageDTO[dto.QuizSearchItemDTO], error) {
	keyword, page, pageSize, err := normalizeSearch(keyword, page, pageSize)
	if err != nil {
		return nil, err
	}
	rows, total, err := s.repo.SearchQuizzes(ctx, keyword, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := &dto.SearchPageDTO[dto.QuizSearchItemDTO]{Data: make([]dto.QuizSearchItemDTO, 0, len(rows)), Total: total, Page: page, PageSize: pageSize}
	for _, r := range rows {
		out.Data = append(out.Data, dto.QuizSearchItemDTO{
			QuizID: r.QuizID, Title: r.Title, Snippet: searchSnippet(r.Description), LessonID: r.LessonID,
			Course: dto.SearchCourseRefDTO{ID: r.CourseID, Slug: r.CourseSlug, Title: r.CourseTitle, ThumbnailURL: r.CourseThumbnail},
		})
	}
	return out, nil
}

// normalizeSearch: cắt khoảng trắng hai đầu và kiểm từ khoá; page < 1 về 1, page_size ngoài 1..50 về 20.
func normalizeSearch(keyword string, page, pageSize int) (string, int, int, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return "", 0, 0, ErrSearchKeywordRequired
	}
	if utf8.RuneCountInString(keyword) > searchKeywordMaxRunes {
		return "", 0, 0, ErrSearchKeywordTooLong
	}
	if page < 1 {
		page = 1
	}
	pageSize = utils.ClampPageSize(pageSize, searchPageSizeDefault, searchPageSizeMax)
	return keyword, page, pageSize, nil
}

// searchSnippet: tối đa 160 ký tự đầu của mô tả (gộp khoảng trắng), thêm "…" khi bị cắt; nil khi không có mô tả.
func searchSnippet(desc *string) *string {
	if desc == nil {
		return nil
	}
	text := strings.Join(strings.Fields(*desc), " ")
	if text == "" {
		return nil
	}
	if r := []rune(text); len(r) > searchSnippetMaxRunes {
		text = strings.TrimSpace(string(r[:searchSnippetMaxRunes])) + "…"
	}
	return &text
}
