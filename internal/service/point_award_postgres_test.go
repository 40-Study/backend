package service

// Điểm thưởng tự động: đạt quiz chính thức lần đầu, hoàn thành bài, hoàn thành khoá cộng vào user_points +
// point_transactions + bảng xếp hạng tuần/tháng; làm lại, nộp lại, retry hay gọi song song không bao giờ cộng hai lần.
// Postgres thật.

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func userPointsOf(t *testing.T, w *quizCompletionWorld, userID uuid.UUID) model.UserPoint {
	t.Helper()
	var up model.UserPoint
	w.db.Where("user_id = ?", userID).Find(&up)
	return up
}

// countingAwardStore đếm số lần mở transaction cộng điểm (kiểm việc không cộng lại thì không gọi tới DB).
type countingAwardStore struct {
	inner pointAwardStore
	calls int
}

func (c *countingAwardStore) AwardOnce(ctx context.Context, a repository.PointAward) (bool, error) {
	c.calls++
	return c.inner.AwardOnce(ctx, a)
}

func TestPointAwards_QuizBaiKhoaCongMotLan_Postgres(t *testing.T) {
	w := newQuizCompletionWorld(t, 1, false)
	store := &countingAwardStore{inner: repository.NewPointAwardRepository(w.db)}
	points := NewPointAwardService(store)
	w.quiz.SetPointAwards(points)
	w.enroll.SetPointAwards(points)

	// Trượt và luyện tập không cộng gì.
	w.attempt(w.student.ID, QuizAttemptModeOfficial, w.wrong)
	w.attempt(w.student.ID, "practice", w.correct)
	if up := userPointsOf(t, w, w.student.ID); up.TotalPoints != 0 {
		t.Fatalf("trượt/luyện tập không được cộng điểm, có %d", up.TotalPoints)
	}

	// Đạt chính thức: quiz + bài (bài duy nhất nên khoá xong) = 20 + 10 + 100.
	w.attempt(w.student.ID, QuizAttemptModeOfficial, w.correct)
	want := pointAwardRules[PointTypeQuizPass].Points + pointAwardRules[PointTypeLessonComplete].Points + pointAwardRules[PointTypeCourseComplete].Points
	up := userPointsOf(t, w, w.student.ID)
	if up.TotalPoints != want || up.CurrentPoints != want || up.LifetimePoints != want {
		t.Fatalf("đạt quiz + xong bài + xong khoá phải được %d điểm, có %+v", want, up)
	}

	// Đạt lại lần nữa: không cộng thêm; bài và khoá đã xong nên không mở transaction cộng điểm nào cho chúng.
	before := store.calls
	w.attempt(w.student.ID, QuizAttemptModeOfficial, w.correct)
	if up := userPointsOf(t, w, w.student.ID); up.TotalPoints != want {
		t.Fatalf("đạt lại không được cộng thêm, có %d (muốn %d)", up.TotalPoints, want)
	}
	if extra := store.calls - before; extra > 1 {
		t.Fatalf("đạt lại chỉ được thử cộng điểm quiz (1 lần), đã gọi %d lần", extra)
	}

	// Người soạn quiz (giảng viên chủ khoá, không ghi danh) làm và đạt: không được điểm.
	w.attempt(w.teacher.ID, QuizAttemptModeOfficial, w.correct)
	if up := userPointsOf(t, w, w.teacher.ID); up.TotalPoints != 0 {
		t.Fatalf("người soạn quiz không được cày điểm từ quiz của mình, có %d", up.TotalPoints)
	}

	var txs []model.PointTransaction
	w.db.Where("user_id = ?", w.student.ID).Order("created_at, balance").Find(&txs)
	if len(txs) != 3 {
		t.Fatalf("phải có đúng 3 giao dịch điểm (quiz, bài, khoá), có %d", len(txs))
	}
	if last := txs[len(txs)-1]; last.Balance != want {
		t.Fatalf("số dư sau giao dịch cuối phải là %d, nhận %d", want, last.Balance)
	}
	for _, pt := range []string{"weekly", "monthly"} {
		var le model.LeaderboardEntry
		w.db.Where("user_id = ? AND period_type = ? AND period = ?", w.student.ID, pt, repository.CurrentPeriod(pt)).Find(&le)
		if le.Points != want || le.LessonsCompleted != 1 || le.QuizzesCompleted != 1 {
			t.Fatalf("bảng xếp hạng %s kỳ hiện tại phải có %d điểm, 1 bài, 1 quiz: %+v", pt, want, le)
		}
	}
}

// Cùng một khoá gọi song song từ nhiều kết nối: chỉ một lần được cộng.
func TestPointAwards_GoiSongSongChiCongMotLan_Postgres(t *testing.T) {
	w := newQuizCompletionWorld(t, 1, false)
	points := NewPointAwardService(repository.NewPointAwardRepository(w.db))
	lessonID := w.lessons[0].ID

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			points.LessonCompleted(context.Background(), w.student.ID, lessonID)
		}()
	}
	wg.Wait()
	// Khoá khác (bài khác) vẫn cộng bình thường.
	points.LessonCompleted(context.Background(), w.student.ID, uuid.New())

	want := 2 * pointAwardRules[PointTypeLessonComplete].Points
	if up := userPointsOf(t, w, w.student.ID); up.TotalPoints != want {
		t.Fatalf("8 lần song song cùng bài + 1 bài khác phải được %d điểm, có %d", want, up.TotalPoints)
	}
	var n int64
	w.db.Model(&model.PointTransaction{}).Where("user_id = ?", w.student.ID).Count(&n)
	if n != 2 {
		t.Fatalf("phải có 2 giao dịch, có %d", n)
	}
	var entries int64
	w.db.Model(&model.LeaderboardEntry{}).Where("user_id = ? AND period_type = 'weekly'", w.student.ID).Count(&entries)
	if entries != 1 {
		t.Fatalf("chỉ được một dòng bảng xếp hạng tuần, có %d", entries)
	}
}
