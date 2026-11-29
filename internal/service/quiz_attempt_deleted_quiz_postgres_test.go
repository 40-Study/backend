package service

import (
	"context"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// MEDIUM-2 (review 261129, Postgres thật): giảng viên xoá mềm quiz sau khi học viên đã làm bài. Học viên và phụ huynh mở
// lại bài làm cũ phải nhận được bài làm (không 404), đáp án bị ẩn. Bỏ nhánh quizGone trong GetAttemptByID -> ĐỎ
// (ErrQuizNotFound từ checkStandaloneQuizReader/answersHiddenFrom).
func TestGetAttemptByID_QuizDaXoaMem_VanTraBaiLamVaAnDapAn(t *testing.T) {
	f := newS2Fixture(t)
	teacher, student, parent := f.user("teacher"), f.user("student"), f.user("parent")
	course := f.course(teacher)
	quiz := model.Quiz{CourseID: &course.ID, CreatedBy: &teacher.ID, Title: "quiz se bi xoa"}
	if err := f.db.Create(&quiz).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Model(&model.Quiz{}).Where("id = ?", quiz.ID).Update("show_correct_answers", true).Error; err != nil {
		t.Fatal(err)
	}
	expl := "giải thích"
	q := model.Question{QuizID: quiz.ID, QuestionText: "Câu hỏi", QuestionType: "single_choice", Explanation: &expl, Points: decimal.NewFromInt(1), DisplayOrder: 1}
	if err := f.db.Create(&q).Error; err != nil {
		t.Fatal(err)
	}
	right := model.QuestionAnswer{QuestionID: q.ID, AnswerText: "đúng", IsCorrect: true, DisplayOrder: 1}
	if err := f.db.Create(&right).Error; err != nil {
		t.Fatal(err)
	}
	done := time.Now()
	att := model.QuizAttempt{UserID: student.ID, QuizID: quiz.ID, Mode: "practice", CompletedAt: &done}
	if err := f.db.Create(&att).Error; err != nil {
		t.Fatal(err)
	}
	yes := true
	if err := f.db.Create(&model.QuizAttemptAnswer{AttemptID: att.ID, QuestionID: q.ID, SelectedAnswerIDs: []string{right.ID.String()}, IsCorrect: &yes, PointsEarned: decimal.NewFromInt(1)}).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.db.Create(&model.ParentStudentRelation{ParentUserID: parent.ID, StudentUserID: student.ID, Status: model.ParentStudentRelationStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	// Xoá mềm quiz (deleted_at), đúng như DeleteQuiz.
	if err := f.db.Delete(&model.Quiz{}, "id = ?", quiz.ID).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewQuizService(repository.NewQuizRepository(f.db), nil, repository.NewCourseRepository(f.db),
		repository.NewSectionRepository(f.db), repository.NewLessonRepository(f.db), nil, repository.NewEnrollmentRepository(f.db))
	svc.SetParentLinkChecker(repository.NewParentStudentRepository(f.db))

	for who, viewer := range map[string]model.User{"học viên": student, "phụ huynh": parent} {
		got, err := svc.GetAttemptByID(context.Background(), att.ID, viewer.ID, false)
		if err != nil {
			t.Fatalf("%s: err=%v, muốn trả bài làm", who, err)
		}
		if got.ID != att.ID || len(got.Answers) != 1 {
			t.Fatalf("%s: attempt=%s rows=%d, muốn đúng bài làm 1 dòng", who, got.ID, len(got.Answers))
		}
		if !got.AnswersHidden || got.Answers[0].CorrectAnswerIDs != nil || got.Answers[0].Explanation != nil {
			t.Errorf("%s: quiz đã xoá phải ẩn đáp án: %+v", who, got.Answers[0])
		}
	}
}
