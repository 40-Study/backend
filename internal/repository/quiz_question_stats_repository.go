package repository

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// QuizQuestionStatsRepository: thống kê theo câu hỏi của một quiz (contract C1 question-stats, lane BE-TRACK).
type QuizQuestionStatsRepository struct {
	db *gorm.DB
}

func NewQuizQuestionStatsRepository(db *gorm.DB) *QuizQuestionStatsRepository {
	return &QuizQuestionStatsRepository{db: db}
}

// QuestionAnswerStat: số liệu thô của một câu hỏi trên các lượt làm ĐÃ NỘP.
//   - Answered: số câu trả lời đã ghi (mọi lượt, mọi người).
//   - Graded / Wrong: số câu đã chấm (is_correct khác NULL) và số câu sai — câu tự luận chưa chấm không vào mẫu số.
//   - FirstGraded / FirstCorrect: chỉ xét lượt nộp SỚM NHẤT của từng học viên có trả lời câu đó.
type QuestionAnswerStat struct {
	QuestionID   uuid.UUID
	Answered     int
	Graded       int
	Wrong        int
	FirstGraded  int
	FirstCorrect int
}

func (r *QuizQuestionStatsRepository) ListQuestionAnswerStats(ctx context.Context, quizID uuid.UUID) ([]QuestionAnswerStat, error) {
	var out []QuestionAnswerStat
	err := r.db.WithContext(ctx).Raw(`
WITH answers AS (
	SELECT a.question_id, a.is_correct, t.user_id,
		ROW_NUMBER() OVER (PARTITION BY t.user_id, a.question_id ORDER BY t.started_at, t.id) AS nth
	FROM quiz_attempt_answers a
	JOIN quiz_attempts t ON t.id = a.attempt_id
	WHERE t.quiz_id = ? AND t.completed_at IS NOT NULL
)
SELECT question_id,
	COUNT(*) AS answered,
	COUNT(is_correct) AS graded,
	COUNT(*) FILTER (WHERE is_correct = FALSE) AS wrong,
	COUNT(is_correct) FILTER (WHERE nth = 1) AS first_graded,
	COUNT(*) FILTER (WHERE nth = 1 AND is_correct = TRUE) AS first_correct
FROM answers
GROUP BY question_id`, quizID).Scan(&out).Error
	return out, err
}
