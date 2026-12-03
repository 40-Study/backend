package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// GET /attempts/:attemptId/progress trả lại đáp án đang làm đã lưu qua save-answer (Redis) để client khôi phục bài sau khi
// đóng app/đổi thiết bị; câu lưu lại nhiều lần lấy bản mới nhất; bài đã nộp hoặc người khác thì không có gì để khôi phục.
// Quiz gắn cuộc thi: thí sinh không dùng được cả save-answer lẫn progress (QUIZ_LOCKED_BY_CONTEST), tức route này không
// phục vụ cuộc thi.
func TestQuizAttemptProgress_TraDapAnDaLuu(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc := NewQuizService(repository.NewQuizRepository(f.db), rdb, repository.NewCourseRepository(f.db),
		repository.NewSectionRepository(f.db), repository.NewLessonRepository(f.db), nil, repository.NewEnrollmentRepository(f.db))
	svc.SetContestGate(NewContestService(repository.NewContestRepository(f.db), nil, nil, nil))

	teacher, student, other := f.user("teacher"), f.user("student"), f.user("other")
	courseID, _ := f.course(teacher)
	quiz := f.standaloneQuiz(teacher, false)
	f.attachQuiz(quiz.ID, "course_id", courseID)
	f.enroll(student, courseID)
	f.enroll(other, courseID)

	attempt := model.QuizAttempt{UserID: student, QuizID: quiz.ID, Mode: "official", StartedAt: time.Now()}
	mustCreate(t, f.db, &attempt)

	empty, err := svc.GetAttemptProgress(ctx, attempt.ID, student, false)
	if err != nil || empty.SavedAnswers == nil || len(*empty.SavedAnswers) != 0 {
		t.Fatalf("chưa lưu gì: err=%v saved=%v, muốn []", err, empty.SavedAnswers)
	}

	save := func(a dto.SaveAnswerDTO) {
		t.Helper()
		if err := svc.SaveAnswer(ctx, attempt.ID, student, false, a); err != nil {
			t.Fatal(err)
		}
	}
	save(dto.SaveAnswerDTO{QuestionID: quiz.SingleQ.String(), SelectedAnswerIDs: []string{quiz.SingleWrong.String()}})
	save(dto.SaveAnswerDTO{QuestionID: quiz.SingleQ.String(), SelectedAnswerIDs: []string{quiz.SingleCorrect.String()}}) // đổi ý
	save(dto.SaveAnswerDTO{QuestionID: quiz.MultiQ.String(), SelectedAnswerIDs: []string{quiz.MultiCorrect[0].String()}})

	got, err := svc.GetAttemptProgress(ctx, attempt.ID, student, false)
	if err != nil {
		t.Fatal(err)
	}
	byQ := map[string][]string{}
	for _, a := range *got.SavedAnswers {
		byQ[a.QuestionID] = a.SelectedAnswerIDs
	}
	if len(byQ) != 2 || len(byQ[quiz.SingleQ.String()]) != 1 || byQ[quiz.SingleQ.String()][0] != quiz.SingleCorrect.String() ||
		len(byQ[quiz.MultiQ.String()]) != 1 || byQ[quiz.MultiQ.String()][0] != quiz.MultiCorrect[0].String() {
		t.Fatalf("saved_answers=%+v, muốn 2 câu với đáp án lưu mới nhất", *got.SavedAnswers)
	}

	if _, err := svc.GetAttemptProgress(ctx, attempt.ID, other, false); !errors.Is(err, ErrQuizAttemptNotFound) {
		t.Fatalf("người khác xem tiến độ: err=%v, muốn ErrQuizAttemptNotFound", err)
	}

	if err := f.db.Model(&attempt).Update("completed_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	done, err := svc.GetAttemptProgress(ctx, attempt.ID, student, false)
	if err != nil || done.SavedAnswers == nil || len(*done.SavedAnswers) != 0 {
		t.Fatalf("bài đã nộp: err=%v saved=%v, muốn [] (không khôi phục bản nháp đè lên bài đã chấm)", err, done.SavedAnswers)
	}
	// Discord bug-report: bài đã nộp thì save-answer bị từ chối và không ghi thêm nháp vào Redis.
	draftKey := attemptCachePrefix + attempt.ID.String()
	draftBefore := mr.HGet(draftKey, quiz.SingleQ.String())
	if err := svc.SaveAnswer(ctx, attempt.ID, student, false, dto.SaveAnswerDTO{QuestionID: quiz.SingleQ.String(),
		SelectedAnswerIDs: []string{quiz.SingleWrong.String()}}); !errors.Is(err, ErrQuizAttemptAlreadySubmitted) {
		t.Fatalf("save-answer sau khi nộp: err=%v, muốn ErrQuizAttemptAlreadySubmitted", err)
	}
	if draftAfter := mr.HGet(draftKey, quiz.SingleQ.String()); draftAfter != draftBefore {
		t.Fatalf("save-answer sau khi nộp vẫn ghi Redis: trước %q, sau %q", draftBefore, draftAfter)
	}

	// Cuộc thi: thí sinh bị khoá ở cả hai route.
	contestQuiz := f.standaloneQuiz(teacher, false)
	now := time.Now()
	mustCreate(t, f.db, &model.Contest{Title: "Thi", Slug: "thi-" + contestQuiz.ID.String()[:8], Type: model.ContestTypeQuiz, Status: "PUBLISHED",
		StartTime: now.Add(-time.Hour), EndTime: now.Add(time.Hour), CreatedBy: teacher, QuizID: &contestQuiz.ID})
	contestAttempt := f.startContestAttempt(contestQuiz.ID, student)
	if err := svc.SaveAnswer(ctx, contestAttempt, student, false, dto.SaveAnswerDTO{QuestionID: contestQuiz.SingleQ.String()}); !errors.Is(err, ErrQuizLockedByContest) {
		t.Fatalf("save-answer bài thi cuộc thi: err=%v, muốn ErrQuizLockedByContest", err)
	}
	if _, err := svc.GetAttemptProgress(ctx, contestAttempt, student, false); !errors.Is(err, ErrQuizLockedByContest) {
		t.Fatalf("progress bài thi cuộc thi: err=%v, muốn ErrQuizLockedByContest", err)
	}
}
