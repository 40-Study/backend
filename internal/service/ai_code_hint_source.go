package service

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Các interface hẹp dưới đây là phần của service sẵn có mà nguồn gợi ý dùng lại: quyền làm bài KHÔNG được định
// nghĩa lại ở đây (AssignmentService.CanView là luật nộp bài S3; GetContentsByLessonID là luật khoá bài, cùng
// cách ExerciseService.lessonExerciseAccess kiểm cho luồng chấm code trong bài học).
type aiHintAssignments interface {
	CanView(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error)
	GetByID(ctx context.Context, id uuid.UUID, includeHidden bool) (*model.Assignment, error)
	GetTestCases(ctx context.Context, assignmentID uuid.UUID, includeHidden bool) ([]model.TestCase, error)
}

type aiHintLessons interface {
	GetContentsByLessonID(ctx context.Context, lessonID, userID uuid.UUID, isAdmin bool) ([]dto.LessonContentResponseDTO, error)
}

type aiHintExercises interface {
	GetExerciseByID(ctx context.Context, id uuid.UUID, includeHidden bool) (*dto.ExerciseDetailDTO, error)
}

type aiHintStore interface {
	LessonContent(ctx context.Context, contentID uuid.UUID) (*repository.HintLessonContent, error)
	AssignmentVerdict(ctx context.Context, assignmentID, userID uuid.UUID, submissionID *uuid.UUID) (string, bool, error)
	ExerciseVerdict(ctx context.Context, exerciseID, userID uuid.UUID, submissionID *uuid.UUID) (string, bool, error)
}

var (
	errHintExerciseNotFound   = apperr.NotFound("Không tìm thấy bài tập.")
	errHintSubmissionNotFound = apperr.NotFound("Không tìm thấy bài nộp.")
	errHintLessonLocked       = apperr.ForbiddenCode("LESSON_LOCKED", "Bạn chưa được phép làm bài tập này.")
)

// CodeHintSource: CodeHintContextSource thật trên các service/repo sẵn có.
type CodeHintSource struct {
	assignments aiHintAssignments
	lessons     aiHintLessons
	exercises   aiHintExercises
	store       aiHintStore
}

func NewCodeHintSource(assignments aiHintAssignments, lessons aiHintLessons, exercises aiHintExercises, store aiHintStore) *CodeHintSource {
	return &CodeHintSource{assignments: assignments, lessons: lessons, exercises: exercises, store: store}
}

func (s *CodeHintSource) AssignmentProblem(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool, submissionID *uuid.UUID) (*CodeHintProblem, error) {
	ok, err := s.assignments.CanView(ctx, assignmentID, userID, isAdmin)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errHintExerciseNotFound
	}
	a, err := s.assignments.GetByID(ctx, assignmentID, false)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, errHintExerciseNotFound
	}
	verdict, found, err := s.store.AssignmentVerdict(ctx, assignmentID, userID, submissionID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errHintSubmissionNotFound
	}
	// includeHidden=false: repo chỉ trả test công khai; buildCodeHintMessage còn lọc Hidden lần nữa.
	tests, err := s.assignments.GetTestCases(ctx, assignmentID, false)
	if err != nil {
		return nil, err
	}
	p := &CodeHintProblem{Title: a.Title, Description: a.Description, LastVerdict: verdict}
	for _, t := range tests {
		p.SampleTests = append(p.SampleTests, CodeHintSample{Input: t.Input, ExpectedOutput: t.ExpectedOutput, Hidden: t.IsHidden})
	}
	return p, nil
}

func (s *CodeHintSource) LessonExerciseProblem(ctx context.Context, contentID, userID uuid.UUID, isAdmin bool, submissionID *uuid.UUID) (*CodeHintProblem, error) {
	content, err := s.store.LessonContent(ctx, contentID)
	if err != nil {
		return nil, err
	}
	if content == nil || content.Type != "exercise" || content.ExerciseID == nil {
		return nil, errHintExerciseNotFound
	}
	if err := s.ensureLessonVisible(ctx, content.LessonID, contentID, userID, isAdmin); err != nil {
		return nil, err
	}
	exercise, err := s.exercises.GetExerciseByID(ctx, *content.ExerciseID, false)
	if err != nil || exercise == nil {
		return nil, errHintExerciseNotFound
	}
	verdict, found, err := s.store.ExerciseVerdict(ctx, *content.ExerciseID, userID, submissionID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errHintSubmissionNotFound
	}
	p := &CodeHintProblem{Title: exercise.Title, Description: exercise.Description, LastVerdict: verdict}
	for _, t := range exercise.TestCases {
		p.SampleTests = append(p.SampleTests, CodeHintSample{Input: t.Input, ExpectedOutput: t.ExpectedOutput, Hidden: t.IsHidden})
	}
	return p, nil
}

// ensureLessonVisible: người gọi phải thấy nội dung này qua luật khoá bài; khoá -> 403 LESSON_LOCKED, khoá học ẩn
// hoặc dữ liệu lệch -> 404 (không lộ bài tồn tại), lỗi hạ tầng giữ nguyên để handler trả 500.
func (s *CodeHintSource) ensureLessonVisible(ctx context.Context, lessonID, contentID, userID uuid.UUID, isAdmin bool) error {
	contents, err := s.lessons.GetContentsByLessonID(ctx, lessonID, userID, isAdmin)
	switch {
	case errors.Is(err, ErrLessonLocked):
		return errHintLessonLocked
	case errors.Is(err, ErrCourseHidden), errors.Is(err, ErrLessonNotInCourse):
		return errHintExerciseNotFound
	case err != nil:
		return err
	}
	for _, c := range contents {
		if c.ID == contentID {
			return nil
		}
	}
	return errHintExerciseNotFound
}
