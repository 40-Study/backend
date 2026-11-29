package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// QuizQuestionStatsService: GET /quizzes/:id/question-stats (contract C1). Tách khỏi QuizService để không phình
// QuizServiceInterface mà nhiều fake test đang cài; dùng lại ĐÚNG ba cổng quyền của GET /quizzes/:id/statistics
// (cuộc thi, quiz độc lập, chủ quiz/giảng viên chủ khoá/admin) nên hai route không lệch luật.
type QuizQuestionStatsService struct {
	quiz *QuizService
	repo *repository.QuizQuestionStatsRepository
}

func NewQuizQuestionStatsService(quiz *QuizService, repo *repository.QuizQuestionStatsRepository) *QuizQuestionStatsService {
	return &QuizQuestionStatsService{quiz: quiz, repo: repo}
}

func (s *QuizQuestionStatsService) GetQuestionStats(ctx context.Context, quizID, userID uuid.UUID, isAdmin bool) (*dto.QuestionStatsDTO, error) {
	if err := s.quiz.checkContestAccess(ctx, quizID, userID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.quiz.checkStandaloneQuizReader(ctx, quizID, userID, isAdmin); err != nil {
		return nil, err
	}
	if err := s.quiz.checkQuizResultsManager(ctx, quizID, userID, isAdmin); err != nil {
		return nil, err
	}
	quiz, err := s.quiz.repo.GetQuizByID(ctx, quizID)
	if err != nil {
		return nil, err
	}
	if quiz == nil {
		return nil, ErrQuizResultsNotFound
	}
	questions, err := s.quiz.repo.GetQuestionsByQuizID(ctx, quizID)
	if err != nil {
		return nil, err
	}
	rows, err := s.repo.ListQuestionAnswerStats(ctx, quizID)
	if err != nil {
		return nil, err
	}
	byQuestion := make(map[uuid.UUID]repository.QuestionAnswerStat, len(rows))
	for _, r := range rows {
		byQuestion[r.QuestionID] = r
	}
	out := &dto.QuestionStatsDTO{Items: make([]dto.QuestionStatDTO, 0, len(questions))}
	for _, q := range questions {
		st := byQuestion[q.ID]
		out.Items = append(out.Items, dto.QuestionStatDTO{
			QuestionID: q.ID, Content: q.QuestionText, Attempts: st.Answered,
			WrongRate: ratio(st.Wrong, st.Graded), FirstTryCorrectRate: ratio(st.FirstCorrect, st.FirstGraded),
			// Hệ thống chỉ lưu thời gian của CẢ lượt làm (quiz_attempts.time_spent_seconds), không lưu theo câu: trả null thay
			// vì chia đều — con số chia đều sẽ giống nhau mọi câu và đánh lừa giảng viên (contract: không bịa).
			AvgThinkSeconds: nil,
		})
	}
	return out, nil
}

// ratio: tỉ lệ làm tròn 4 chữ số; mẫu số 0 (chưa ai làm / chưa chấm) trả 0.
func ratio(num, den int) float64 {
	if den == 0 {
		return 0
	}
	return float64(int(float64(num)/float64(den)*10000+0.5)) / 10000
}
