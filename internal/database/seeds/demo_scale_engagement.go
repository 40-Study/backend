package seeds

import (
	"sort"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// demo_scale_engagement.go — điểm, chuỗi ngày học, huy hiệu, bảng xếp hạng tuần/tháng và danh sách mong muốn.
// Mọi con số suy ra từ hoạt động học thật đã sinh (bài hoàn thành, khoá xong, đánh giá), như seed engagement demo cũ,
// nên điểm/chuỗi/huy hiệu không thể lệch với tiến độ hiển thị.

const (
	scalePointsPerLesson = 10
	scalePointsPerCourse = 150
	scalePointsPerReview = 20
)

// scaleAchievementRules: slug huy hiệu (đã có trong demoAchievements) và điểm thưởng tương ứng.
var scaleAchievementPoints = map[string]int{
	"buoc-chan-dau-tien": 50, "hoc-vien-cham-chi": 200, "hoan-thanh-khoa-dau-tien": 300, "nguoi-danh-gia": 50, "chuoi-7-ngay": 100,
}

type scaleAchieved struct {
	Slug string
	At   time.Time
}

type scaleEngagement struct {
	points    []model.UserPoint
	streaks   []model.UserStreak
	userAch   []model.UserAchievement
	board     []model.LeaderboardEntry
	wishlists []model.Wishlist
	achieved  map[*scaleUser][]scaleAchieved
}

func scaleDay(t time.Time) time.Time {
	v := t.In(seedZone)
	return time.Date(v.Year(), v.Month(), v.Day(), 0, 0, 0, 0, seedZone)
}

// scaleStreaks: chuỗi hiện tại (còn giữ nếu ngày học cuối là hôm nay hoặc hôm qua), chuỗi dài nhất và ngày kết thúc của nó.
func scaleStreaks(times []time.Time, today time.Time) (cur, longest int, longestEnd, last time.Time, active int) {
	seen := map[time.Time]bool{}
	var days []time.Time
	for _, t := range times {
		if d := scaleDay(t); !seen[d] {
			seen[d] = true
			days = append(days, d)
		}
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })
	run := 0
	for i, d := range days {
		if i > 0 && d.Equal(days[i-1].AddDate(0, 0, 1)) {
			run++
		} else {
			run = 1
		}
		if run > longest {
			longest, longestEnd = run, d
		}
	}
	if len(days) > 0 {
		last, cur = days[len(days)-1], run
		if last.Before(today.AddDate(0, 0, -1)) {
			cur = 0
		}
	}
	return cur, longest, longestEnd, last, len(days)
}

func (w *scaleWorld) buildScaleEngagement(rv *scaleReviewRows) *scaleEngagement {
	r := scaleRand("engagement")
	out := &scaleEngagement{achieved: map[*scaleUser][]scaleAchieved{}}
	reviewAt := map[*scaleUser]time.Time{}
	byID := map[uuid.UUID]*scaleUser{}
	for _, s := range w.students {
		byID[s.User.ID] = s
	}
	for _, rvw := range rv.reviews {
		if s := byID[rvw.UserID]; s != nil {
			if t, ok := reviewAt[s]; !ok || rvw.CreatedAt.Before(t) {
				reviewAt[s] = rvw.CreatedAt
			}
		}
	}
	weekly, monthly := repository.CurrentPeriod("weekly"), repository.CurrentPeriod("monthly")
	var weeklyRows, monthlyRows []model.LeaderboardEntry
	for _, s := range w.students {
		f := w.learn.facts[s]
		if f == nil || len(f.LessonTimes) == 0 {
			continue
		}
		sort.Slice(f.LessonTimes, func(i, j int) bool { return f.LessonTimes[i].Before(f.LessonTimes[j]) })
		cur, longest, longestEnd, last, active := scaleStreaks(f.LessonTimes, w.now)
		got := []scaleAchieved{{"buoc-chan-dau-tien", f.LessonTimes[0]}}
		if len(f.LessonTimes) >= 20 {
			got = append(got, scaleAchieved{"hoc-vien-cham-chi", f.LessonTimes[19]})
		}
		if f.Courses > 0 {
			got = append(got, scaleAchieved{"hoan-thanh-khoa-dau-tien", w.firstScaleCompletion(s)})
		}
		if at, ok := reviewAt[s]; ok {
			got = append(got, scaleAchieved{"nguoi-danh-gia", at})
		}
		if longest >= 7 {
			got = append(got, scaleAchieved{"chuoi-7-ngay", longestEnd.Add(21 * time.Hour)})
		}
		out.achieved[s] = got
		total := scalePointsPerLesson*len(f.LessonTimes) + scalePointsPerCourse*f.Courses + scalePointsPerReview*rv.byUser[s]
		for _, a := range got {
			total += scaleAchievementPoints[a.Slug]
			if id, ok := w.base.achievements[a.Slug]; ok {
				out.userAch = append(out.userAch, model.UserAchievement{ID: scaleID("user_achievement", s.User.Email, a.Slug), CreatedAt: a.At,
					UserID: s.User.ID, AchievementID: id, EarnedAt: a.At, Progress: 100})
			}
		}
		level, prog := model.LevelFromPoints(total)
		out.points = append(out.points, model.UserPoint{ID: scaleID("user_point", s.User.Email), CreatedAt: f.LessonTimes[0], UpdatedAt: last,
			UserID: s.User.ID, TotalPoints: total, CurrentPoints: total, LifetimePoints: total, Level: level, LevelProgress: prog})
		lastDate := last
		out.streaks = append(out.streaks, model.UserStreak{ID: scaleID("user_streak", s.User.Email), CreatedAt: f.LessonTimes[0], UpdatedAt: last, UserID: s.User.ID,
			CurrentStreak: cur, LongestStreak: longest, LastCheckinDate: &lastDate, TotalCheckins: active})
		weeklyRows = append(weeklyRows, w.scaleBoardRow(s, f, "weekly", weekly, 7))
		monthlyRows = append(monthlyRows, w.scaleBoardRow(s, f, "monthly", monthly, 30))
	}
	out.board = append(scaleRankBoard(weeklyRows), scaleRankBoard(monthlyRows)...)
	out.wishlists = w.buildScaleWishlists(r)
	return out
}

func (w *scaleWorld) firstScaleCompletion(s *scaleUser) time.Time {
	var first time.Time
	for _, e := range w.plan.enrolls {
		if res := w.learn.done[e]; e.Student == s && res != nil && res.Finished && (first.IsZero() || res.CompletedAt.Before(first)) {
			first = res.CompletedAt
		}
	}
	return first
}

func (w *scaleWorld) scaleBoardRow(s *scaleUser, f *scaleFacts, kind, period string, days int) model.LeaderboardEntry {
	since := w.now.AddDate(0, 0, -days)
	lessons := 0
	for _, t := range f.LessonTimes {
		if !t.Before(since) {
			lessons++
		}
	}
	return model.LeaderboardEntry{ID: scaleID("leaderboard", s.User.Email, kind, period), CreatedAt: w.now, UserID: s.User.ID, Period: period, PeriodType: kind,
		Points: lessons * scalePointsPerLesson, LessonsCompleted: lessons, StudyMinutes: lessons * 14}
}

// scaleRankBoard giữ người có hoạt động trong kỳ và xếp hạng theo điểm (đồng điểm: theo id để ổn định).
func scaleRankBoard(rows []model.LeaderboardEntry) []model.LeaderboardEntry {
	var kept []model.LeaderboardEntry
	for _, r := range rows {
		if r.Points > 0 {
			kept = append(kept, r)
		}
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Points != kept[j].Points {
			return kept[i].Points > kept[j].Points
		}
		return kept[i].UserID.String() < kept[j].UserID.String()
	})
	for i := range kept {
		kept[i].Rank = i + 1
	}
	return kept
}
