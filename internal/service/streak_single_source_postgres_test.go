package service

// Chuỗi ngày học chỉ có MỘT nguồn: header (/student/learning-streak), trang xu (/gamification/streak/me), hồ sơ công khai
// và tổng quan con của phụ huynh phải ra cùng một con số, dù user_streaks (bảng cũ) đang ghi số khác.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestStreak_AllReadersShareLearningActivitySource(t *testing.T) {
	f := newInsightFx(t)
	st := f.student(f.class)
	// Học hôm nay + 2 ngày trước đó (chuỗi hiện tại 3), nghỉ ngày thứ 3, rồi học 5 ngày liên tiếp (chuỗi dài nhất 5).
	for _, d := range []int{0, 1, 2, 4, 5, 6, 7, 8} {
		f.studyOn(st, d)
	}
	// Bảng cũ đang lệch hẳn: không được dùng làm nguồn của số hiển thị.
	last := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	f.must(f.db.Create(&model.UserStreak{UserID: st.ID, CurrentStreak: 11, LongestStreak: 2, FreezeCount: 3, LastCheckinDate: &last}).Error)
	ctx := context.Background()

	header, err := f.svc.GetMyLearningStreak(ctx, st.ID)
	if err != nil || header.CurrentStreak != 3 || header.LongestStreak != 5 || !header.ActiveToday {
		t.Fatalf("header: %+v %v", header, err)
	}

	streaks := NewStreakService(f.db, 50)
	streaks.now = func() time.Time { return f.now }
	coins, err := streaks.GetMine(ctx, st.ID)
	if err != nil || coins.CurrentStreak != header.CurrentStreak || coins.LongestStreak != header.LongestStreak || coins.FreezeCount != 3 {
		t.Fatalf("trang xu phải khớp header và vẫn giữ freeze: %+v %v", coins, err)
	}

	stats := repository.NewUserStatsRepository(f.db)
	stats.SetLearningStreak(NewLearningStreakLookup(f.db, func() time.Time { return f.now }))
	profile, err := stats.GetPublicProfile(ctx, st.ID)
	if err != nil || profile == nil || profile.CurrentStreak != 3 || profile.LongestStreak != 5 {
		t.Fatalf("hồ sơ công khai/phụ huynh phải khớp header: %+v %v", profile, err)
	}
}
