package service

import (
	"testing"
	"time"

	"study.com/v1/internal/model"
)

func r(start, end float64) model.PlayedRange { return model.PlayedRange{Start: start, End: end} }

func TestAccrueProgressCredit(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }

	if got := AccrueProgressCredit(0, nil, now); got != initialProgressCreditSeconds {
		t.Errorf("chưa có mốc: %v, muốn %v", got, initialProgressCreditSeconds)
	}
	if got := AccrueProgressCredit(0, ago(10*time.Second), now); got < 20 || got > 23 {
		t.Errorf("10s thực với 2x: %v, muốn trong [20,23]", got)
	}
	if got := AccrueProgressCredit(5, ago(0), now); got != 5 {
		t.Errorf("elapsed 0 phải giữ nguyên số dư: %v", got)
	}
	future := now.Add(time.Hour)
	if got := AccrueProgressCredit(7, &future, now); got != 7 {
		t.Errorf("đồng hồ lùi phải coi elapsed = 0: %v", got)
	}
	if got := AccrueProgressCredit(0, ago(24*time.Hour), now); got != maxProgressCreditSeconds {
		t.Errorf("phải chạm trần: %v", got)
	}
	if got := AccrueProgressCredit(-50, ago(0), now); got != 0 {
		t.Errorf("số dư âm trong DB phải về 0: %v", got)
	}
}

func TestCreditNewPlayedRanges(t *testing.T) {
	t.Run("đủ ngân sách thì nhận hết", func(t *testing.T) {
		got, total, credited := CreditNewPlayedRanges(nil, []model.PlayedRange{r(0, 10), r(20, 30)}, 100, 100)
		if total != 20 || credited != 20 || !sameRanges(got, model.PlayedRanges{r(0, 10), r(20, 30)}) {
			t.Fatalf("got %+v total=%d credited=%d", got, total, credited)
		}
	})
	t.Run("vượt ngân sách thì cắt đuôi, giữ đoạn đầu", func(t *testing.T) {
		got, total, credited := CreditNewPlayedRanges(nil, []model.PlayedRange{r(0, 100)}, 100, 30)
		if total != 30 || credited != 30 || !sameRanges(got, model.PlayedRanges{r(0, 30)}) {
			t.Fatalf("got %+v total=%d credited=%d", got, total, credited)
		}
	})
	t.Run("đoạn đã tính không tốn ngân sách", func(t *testing.T) {
		stored := model.PlayedRanges{r(0, 50)}
		got, total, credited := CreditNewPlayedRanges(stored, []model.PlayedRange{r(0, 50)}, 100, 0)
		if total != 50 || credited != 0 || !sameRanges(got, stored) {
			t.Fatalf("got %+v total=%d credited=%d", got, total, credited)
		}
	})
	t.Run("chỉ phần mới của khoảng chồng lấn bị tính", func(t *testing.T) {
		stored := model.PlayedRanges{r(10, 20), r(40, 50)}
		got, total, credited := CreditNewPlayedRanges(stored, []model.PlayedRange{r(0, 60)}, 100, 5)
		// phần mới theo thứ tự: [0,10] (10s), [20,40], [50,60] -> nhận 5s đầu của [0,10]
		if credited != 5 || total != 25 || !sameRanges(got, model.PlayedRanges{r(0, 5), r(10, 20), r(40, 50)}) {
			// [0,5] không dính [10,20] nên giữ riêng
			t.Fatalf("got %+v total=%d credited=%d", got, total, credited)
		}
	})
	t.Run("ngân sách 0 không làm mất khoảng đã lưu", func(t *testing.T) {
		stored := model.PlayedRanges{r(0, 40)}
		got, total, credited := CreditNewPlayedRanges(stored, []model.PlayedRange{r(60, 90)}, 100, 0)
		if total != 40 || credited != 0 || !sameRanges(got, stored) {
			t.Fatalf("got %+v total=%d credited=%d", got, total, credited)
		}
	})
	t.Run("khoảng vượt duration vẫn bị clamp trước khi tính", func(t *testing.T) {
		_, total, credited := CreditNewPlayedRanges(nil, []model.PlayedRange{r(90, 500)}, 100, 1000)
		if total != 10 || credited != 10 {
			t.Fatalf("total=%d credited=%d", total, credited)
		}
	})
}
