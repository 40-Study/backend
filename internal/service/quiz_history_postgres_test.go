package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Discord bug-report: GET /me/quiz-history luôn trả []. Nay trả lượt làm của chính mình (mới nhất trước) kèm tên quiz,
// bài học, khoá (qua quizzes.course_id hoặc bài học → chương), có total và phân trang; không gồm lượt thi cuộc thi,
// không gồm lượt của người khác.
func TestQuizHistory_TraLuotLamKemTenQuizVaKhoa(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	svc := NewQuizService(repository.NewQuizRepository(f.db), nil, repository.NewCourseRepository(f.db),
		repository.NewSectionRepository(f.db), repository.NewLessonRepository(f.db), nil, repository.NewEnrollmentRepository(f.db))

	teacher, student, other := f.user("teacher"), f.user("student"), f.user("other")
	courseID, lessonID := f.course(teacher)
	viaLesson := f.standaloneQuiz(teacher, false)
	f.attachQuiz(viaLesson.ID, "lesson_id", lessonID)
	viaCourse := f.standaloneQuiz(teacher, false)
	f.attachQuiz(viaCourse.ID, "course_id", courseID)
	contestQuiz := f.standaloneQuiz(teacher, false)

	now := time.Now()
	done, score := now.Add(-time.Hour), decimal.NewFromInt(8)
	older := model.QuizAttempt{UserID: student, QuizID: viaLesson.ID, Mode: "official", StartedAt: now.Add(-2 * time.Hour), CompletedAt: &done, Score: &score}
	newer := model.QuizAttempt{UserID: student, QuizID: viaCourse.ID, Mode: "practice", StartedAt: now.Add(-time.Minute)}
	mustCreate(t, f.db, &older)
	mustCreate(t, f.db, &newer)
	mustCreate(t, f.db, &model.QuizAttempt{UserID: other, QuizID: viaCourse.ID, Mode: "official", StartedAt: now})
	f.startContestAttempt(contestQuiz.ID, student)

	items, total, err := svc.GetMyQuizHistory(ctx, student, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 || items[0].ID != newer.ID || items[1].ID != older.ID {
		t.Fatalf("muốn 2 lượt của chính mình, mới nhất trước, không có lượt thi: total=%d items=%+v", total, items)
	}
	if items[0].QuizTitle == "" || items[0].CourseID == nil || *items[0].CourseID != courseID || items[0].CourseTitle == nil || items[0].LessonID != nil {
		t.Fatalf("quiz gắn khoá: thiếu tên quiz/khoá: %+v", items[0])
	}
	if items[1].LessonID == nil || *items[1].LessonID != lessonID || items[1].LessonTitle == nil ||
		items[1].CourseID == nil || *items[1].CourseID != courseID || items[1].Score == nil || items[1].CompletedAt == nil {
		t.Fatalf("quiz gắn bài học: thiếu bài/khoá/điểm: %+v", items[1])
	}

	page2, total2, err := svc.GetMyQuizHistory(ctx, student, 2, 1)
	if err != nil || total2 != 2 || len(page2) != 1 || page2[0].ID != older.ID {
		t.Fatalf("trang 2 cỡ 1: err=%v total=%d items=%+v", err, total2, page2)
	}
}
