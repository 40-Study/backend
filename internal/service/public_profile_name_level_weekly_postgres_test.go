package service

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// Hồ sơ công khai: (1) chủ hồ sơ chọn hiển thị tên đăng nhập / ẩn danh thì người khác không thấy họ tên thật kể cả khi hồ
// sơ công khai; (2) cấp và % tiến độ cấp suy ra từ tổng điểm chứ không đọc cột level đứng yên; (3) weekly_study_minutes là
// 7 ngày gần nhất theo ngày Việt Nam, gom từ phiên học đã chốt.

func newPublicProfileTestService(f *s2Fixture) *UserStatsService {
	svc := NewUserStatsService(repository.NewUserStatsRepository(f.db), repository.NewUserPreferenceRepository(f.db))
	svc.SetFriendshipChecker(NewFriendshipService(repository.NewFriendshipRepository(f.db), repository.NewUserBlockRepository(f.db)))
	return svc
}

func TestPublicProfile_HoTenTheoCaiDatHienThiTen(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	svc := newPublicProfileTestService(f)
	viewer, admin := f.user("viewer"), f.user("admin")
	full := "Nguyen Van Hien Thi"

	for _, display := range []string{"", "name", "username", "anonymous"} {
		owner := f.user("owner-" + display)
		if err := f.db.Model(&owner).Update("full_name", full).Error; err != nil {
			t.Fatal(err)
		}
		if display != "" {
			if err := f.db.Create(&model.UserPreference{UserID: owner.ID, ProfileVisibility: "public", LeaderboardDisplay: display}).Error; err != nil {
				t.Fatal(err)
			}
		}
		wantNameForOthers := display == "" || display == "name"
		cases := []struct {
			name     string
			id       *uuid.UUID
			admin    bool
			wantName bool
		}{
			{"khách", nil, false, wantNameForOthers},
			{"người dùng khác", &viewer.ID, false, wantNameForOthers},
			{"chính chủ", &owner.ID, false, true},
			{"admin", &admin.ID, true, true},
		}
		for _, c := range cases {
			got, err := svc.GetPublicProfile(ctx, owner.ID, c.id, c.admin)
			if err != nil || got == nil || got.IsPrivate {
				t.Fatalf("display=%q %s: err=%v got=%+v, muốn hồ sơ đầy đủ", display, c.name, err, got)
			}
			hasName := got.FullName != nil && *got.FullName == full
			if hasName != c.wantName || (!c.wantName && got.FullName != nil) {
				t.Errorf("display=%q %s: full_name=%v, muốn thấy họ tên=%v", display, c.name, got.FullName, c.wantName)
			}
			if got.UserName != owner.UserName {
				t.Errorf("display=%q %s: user_name=%q, muốn %q", display, c.name, got.UserName, owner.UserName)
			}
		}
	}
}

func TestPublicProfile_CapDoSuyRaTuTongDiem(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	svc := newPublicProfileTestService(f)

	cases := []struct {
		points, level, progress int
	}{
		{0, 1, 0}, {250, 1, 50}, {499, 1, 99}, {500, 2, 0}, {1850, 4, 70},
	}
	for _, c := range cases {
		owner := f.user("points")
		// Cột level/level_progress cố ý để giá trị mặc định cũ (1, 0) như mọi user ngoài seed: kết quả phải theo tổng điểm.
		if err := f.db.Create(&model.UserPoint{UserID: owner.ID, TotalPoints: c.points, Level: 1, LevelProgress: 0}).Error; err != nil {
			t.Fatal(err)
		}
		got, err := svc.GetPublicProfile(ctx, owner.ID, &owner.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if got.Stats.TotalPoints != c.points || got.Stats.Level != c.level || got.Stats.LevelProgress != c.progress {
			t.Errorf("total_points=%d: level=%d level_progress=%d, muốn %d và %d", c.points, got.Stats.Level, got.Stats.LevelProgress, c.level, c.progress)
		}
	}

	// Chưa có dòng user_points: cấp 1, 0%.
	fresh := f.user("fresh")
	got, err := svc.GetPublicProfile(ctx, fresh.ID, &fresh.ID, false)
	if err != nil || got.Stats.Level != 1 || got.Stats.LevelProgress != 0 {
		t.Errorf("user mới: err=%v stats=%+v, muốn level 1, 0%%", err, got.Stats)
	}
}

func TestPublicProfile_PhutHoc7NgayTheoNgayVietNam(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	svc := newPublicProfileTestService(f)
	// "Hôm nay" = 2026-12-01 giờ Việt Nam; 00:30 sáng VN là 17:30 UTC hôm trước, phải rơi vào ngày VN.
	svc.now = func() time.Time { return time.Date(2026, 12, 1, 10, 0, 0, 0, sessionDayZone) }

	learner := f.user("learner")
	lesson := f.lessonOf(f.course(f.user("teacher")))
	ended := time.Date(2026, 12, 1, 11, 0, 0, 0, sessionDayZone)
	mk := func(at time.Time, activeSeconds int, isEnded bool) {
		s := model.LearningSession{UserID: learner.ID, LessonID: lesson.ID, ClientStartedAt: at, ActiveSeconds: activeSeconds}
		if isEnded {
			s.EndedAt = &ended
		}
		if err := f.db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
		// created_at là mốc gom theo ngày (autoCreateTime): đặt lại cho đúng thời điểm của kịch bản.
		if err := f.db.Model(&s).Update("created_at", at).Error; err != nil {
			t.Fatal(err)
		}
	}
	vn := func(day, hour, minute int) time.Time {
		return time.Date(2026, 11, day, hour, minute, 0, 0, sessionDayZone)
	}
	mk(vn(24, 23, 0), 3600, true)                                     // 23:00 ngày 24/11: trước cửa sổ
	mk(vn(25, 9, 0), 600, true)                                       // ngày đầu cửa sổ (25/11)
	mk(time.Date(2026, 11, 27, 17, 30, 0, 0, time.UTC), 1500, true)   // 00:30 ngày 28/11 giờ VN
	mk(vn(28, 20, 0), 359, true)                                      // cộng dồn cùng ngày 28/11: 1859 giây = 30 phút
	mk(vn(30, 8, 0), 1200, false)                                     // phiên chưa chốt: không tính
	mk(time.Date(2026, 12, 1, 9, 0, 0, 0, sessionDayZone), 900, true) // hôm nay
	mk(time.Date(2026, 12, 2, 1, 0, 0, 0, sessionDayZone), 900, true) // ngày mai (lệch giờ client): không tính

	want := []int{10, 0, 0, 30, 0, 0, 15} // 25/11 .. 01/12
	for _, w := range []struct {
		name  string
		id    *uuid.UUID
		admin bool
	}{{"chính chủ", &learner.ID, false}, {"khách (hồ sơ công khai)", nil, false}} {
		got, err := svc.GetPublicProfile(ctx, learner.ID, w.id, w.admin)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Stats.WeeklyStudyMinutes, want) {
			t.Errorf("%s: weekly_study_minutes=%v, muốn %v", w.name, got.Stats.WeeklyStudyMinutes, want)
		}
	}

	// Hồ sơ riêng tư: người khác nhận mảng rỗng (không lộ thói quen học), không phải 7 số 0.
	if err := f.db.Create(&model.UserPreference{UserID: learner.ID, ProfileVisibility: "private"}).Error; err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetPublicProfile(ctx, learner.ID, nil, false)
	if err != nil || !got.IsPrivate || got.Stats.WeeklyStudyMinutes == nil || len(got.Stats.WeeklyStudyMinutes) != 0 {
		t.Errorf("hồ sơ riêng tư: err=%v stats=%+v, muốn weekly_study_minutes = []", err, got.Stats)
	}
}
