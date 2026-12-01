package service

// Nháp đáp án quiz (hash Redis quiz_attempt:<id> do POST /attempts/:attemptId/save-answer ghi) có hạn, được gia hạn mỗi
// lần lưu, và bị xoá khi nộp bài: trước đây khoá không có TTL và không bao giờ bị xoá. Postgres thật + miniredis.

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
)

func TestQuizSavedAnswers_CoHanVaXoaKhiNop_Postgres(t *testing.T) {
	w := newQuizCompletionWorld(t, 1, false)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	w.quiz.redis = rdb
	ctx := context.Background()

	started, err := w.quiz.StartQuiz(ctx, w.quizID, w.student.ID, false, dto.StartQuizDTO{Mode: QuizAttemptModeOfficial})
	if err != nil {
		t.Fatal(err)
	}
	key := attemptCachePrefix + started.AttemptID.String()
	save := dto.SaveAnswerDTO{QuestionID: w.qID.String(), SelectedAnswerIDs: []string{w.correct.String()}}
	if err := w.quiz.SaveAnswer(ctx, started.AttemptID, w.student.ID, false, save); err != nil {
		t.Fatalf("lưu nháp: %v", err)
	}
	if ttl := mr.TTL(key); ttl <= 0 || ttl > attemptCacheTTL {
		t.Fatalf("nháp đáp án phải có hạn (0, %v], nhận %v", attemptCacheTTL, ttl)
	}
	// Lưu lại sau một lúc thì hạn được gia hạn.
	mr.FastForward(time.Hour)
	if err := w.quiz.SaveAnswer(ctx, started.AttemptID, w.student.ID, false, save); err != nil {
		t.Fatal(err)
	}
	if ttl := mr.TTL(key); ttl != attemptCacheTTL {
		t.Fatalf("lưu lại phải gia hạn về %v, nhận %v", attemptCacheTTL, ttl)
	}

	attemptID := started.AttemptID.String()
	if _, err := w.quiz.SubmitQuiz(ctx, w.quizID, w.student.ID, false, dto.SubmitQuizDTO{
		AttemptID: &attemptID,
		Answers:   []dto.SubmitAnswerDTO{{QuestionID: w.qID.String(), SelectedAnswerIDs: []string{w.correct.String()}}},
	}); err != nil {
		t.Fatalf("nộp bài: %v", err)
	}
	if mr.Exists(key) {
		t.Fatal("nộp bài xong phải xoá nháp đáp án")
	}
}
