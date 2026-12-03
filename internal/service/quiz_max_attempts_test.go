package service

// POST /quizzes/:id/start khi đã dùng hết max_attempts phải trả lỗi có mã ERR_QUIZ_MAX_ATTEMPTS (trước đây là
// errors.New trần nên mobile phải so câu chữ), giữ HTTP 400 như handler vẫn trả, và không tạo attempt mới.

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// fakeQuizRepoMaxAttempts: không cài CreateAttempt (embed interface nil) nên nếu StartQuiz bỏ qua giới hạn mà tạo
// attempt thì test panic ngay.
type fakeQuizRepoMaxAttempts struct {
	fakeQuizRepoForAccessLock
	official int64
}

func (f *fakeQuizRepoMaxAttempts) CountAttemptsByUserAndQuiz(ctx context.Context, userID, quizID uuid.UUID) (int64, error) {
	return f.official, nil
}

func TestStartQuiz_HetLuotLam_TraMaErrQuizMaxAttempts(t *testing.T) {
	max := 2
	quiz := &model.Quiz{Title: "Quiz giới hạn lượt", MaxAttempts: &max}
	quiz.ID = uuid.New()
	repo := &fakeQuizRepoMaxAttempts{fakeQuizRepoForAccessLock: fakeQuizRepoForAccessLock{quiz: quiz}, official: 2}
	s := NewQuizService(repo, nil, nil, nil, nil, nil, nil)

	result, err := s.StartQuiz(context.Background(), quiz.ID, uuid.New(), true, dto.StartQuizDTO{})
	if result != nil {
		t.Fatalf("hết lượt mà vẫn trả kết quả: %+v", result)
	}
	var known *apperr.KnownError
	if !errors.As(err, &known) {
		t.Fatalf("err = %v, muốn *apperr.KnownError", err)
	}
	if known.Code != "ERR_QUIZ_MAX_ATTEMPTS" || known.Status != http.StatusBadRequest {
		t.Errorf("code=%q status=%d, muốn ERR_QUIZ_MAX_ATTEMPTS 400", known.Code, known.Status)
	}
	if known.Fields["error"] != "max attempts reached" {
		t.Errorf("phải giữ khoá error cũ cho client so chữ, nhận %v", known.Fields)
	}
}
