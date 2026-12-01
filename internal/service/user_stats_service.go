package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type UserStatsServiceInterface interface {
	// viewerID nil = khách chưa đăng nhập; viewerIsAdmin = người xem có SYSTEM_SETTINGS_MANAGE.
	GetPublicProfile(ctx context.Context, userID uuid.UUID, viewerID *uuid.UUID, viewerIsAdmin bool) (*dto.PublicProfileResponse, error)
}

type UserStatsService struct {
	repo     *repository.UserStatsRepository
	prefRepo repository.UserPreferenceRepositoryInterface
	// friendChecker quyết định người xem có phải bạn (ACCEPTED, không bị chặn) của chủ hồ sơ không, cho chế
	// độ `friends`. nil = chưa nối: `friends` xử lý như `private` (đóng chứ không mở cửa).
	friendChecker FriendshipChecker
	now           func() time.Time
}

// SetFriendshipChecker nối kiểm tra bạn bè/chặn cho hồ sơ chế độ `friends`.
func (s *UserStatsService) SetFriendshipChecker(c FriendshipChecker) { s.friendChecker = c }

func NewUserStatsService(repo *repository.UserStatsRepository, prefRepo repository.UserPreferenceRepositoryInterface) *UserStatsService {
	return &UserStatsService{repo: repo, prefRepo: prefRepo, now: time.Now}
}

// Giá trị cài đặt "Hiển thị hồ sơ" (user_preferences.profile_visibility).
const (
	ProfileVisibilityPublic  = "public"  // mọi người xem đầy đủ
	ProfileVisibilityFriends = "friends" // chỉ bạn bè ACCEPTED (và chính chủ, admin) xem đầy đủ; người khác như riêng tư
	ProfileVisibilityPrivate = "private" // người khác chỉ thấy tên và avatar
	ProfileVisibilityHidden  = "hidden"  // ẩn hẳn: người khác nhận 404
)

// ErrPublicProfileNotFound: không có người dùng, HOẶC người đó ẩn hồ sơ hẳn với người xem này (404 cho cả
// hai để không lộ việc tài khoản có tồn tại). Handler nhận diện qua message "user not found".
var ErrPublicProfileNotFound = errors.New("user not found")

// ownerPrivacy: hai cài đặt riêng tư của chủ hồ sơ mà hồ sơ công khai áp dụng.
type ownerPrivacy struct {
	visibility         string // user_preferences.profile_visibility
	leaderboardDisplay string // user_preferences.leaderboard_display
}

// hidesFullName: chủ hồ sơ chọn chỉ hiện tên đăng nhập hoặc ẩn danh thì người khác không được thấy họ tên thật, kể cả
// trên hồ sơ công khai (cùng luật với bảng xếp hạng, presentLeaderboardUser).
func (p ownerPrivacy) hidesFullName() bool {
	return p.leaderboardDisplay == LeaderboardDisplayUsername || p.leaderboardDisplay == LeaderboardDisplayAnonymous
}

// loadOwnerPrivacy đọc cài đặt riêng tư của chủ hồ sơ; chưa có dòng cài đặt = công khai, hiện tên thật (mặc định của
// cột). Giá trị visibility lạ trong DB xử lý như riêng tư (fail-closed) ở GetPublicProfile.
func (s *UserStatsService) loadOwnerPrivacy(userID uuid.UUID) (ownerPrivacy, error) {
	out := ownerPrivacy{visibility: ProfileVisibilityPublic, leaderboardDisplay: LeaderboardDisplayName}
	pref, err := s.prefRepo.GetByUserID(userID)
	if err != nil {
		return out, err
	}
	if pref != nil {
		if pref.ProfileVisibility != "" {
			out.visibility = pref.ProfileVisibility
		}
		out.leaderboardDisplay = pref.LeaderboardDisplay
	}
	return out, nil
}

// restrictedProfile — bản rút gọn: chỉ tên đăng nhập + avatar, mọi dữ liệu khác rỗng. Không trả họ tên thật: chủ hồ sơ
// đã chọn riêng tư thì quyết định đó thắng (trước đây vẫn lộ full_name cho người lạ và khách).
func restrictedProfile(row *repository.PublicProfileRow) *dto.PublicProfileResponse {
	return &dto.PublicProfileResponse{
		UserID:               row.UserID,
		UserName:             row.UserName,
		AvatarURL:            row.AvatarURL,
		IsPrivate:            true,
		Stats:                dto.UserStatsDTO{WeeklyStudyMinutes: []int{}},
		FeaturedAchievements: []dto.PublicProfileAchievementDTO{},
		Activity:             []dto.PublicProfileActivityDTO{},
		CompletedCourses:     []dto.PublicProfileCompletedCourseDTO{},
	}
}

// viewerIsFriend — người xem đã đăng nhập, là bạn ACCEPTED của chủ hồ sơ và không có block giữa hai người
// (khoá kép: chặn luôn xoá bạn, nhưng dữ liệu cũ không nhất quán cũng không được mở hồ sơ). Khách, hoặc chưa nối
// checker: false.
func (s *UserStatsService) viewerIsFriend(ctx context.Context, viewerID *uuid.UUID, ownerID uuid.UUID) (bool, error) {
	if viewerID == nil || s.friendChecker == nil {
		return false, nil
	}
	blocked, err := s.friendChecker.IsBlockedEitherWay(ctx, *viewerID, ownerID)
	if err != nil || blocked {
		return false, err
	}
	return s.friendChecker.AreFriends(ctx, *viewerID, ownerID)
}

// GetPublicProfile (S6): trước đây bỏ qua hoàn toàn cài đặt riêng tư, ai (kể cả khách) cũng thấy đầy đủ
// hồ sơ, thành tích, hoạt động, khoá đã hoàn thành. Nay: chủ hồ sơ và admin luôn thấy đầy đủ; người khác
// theo cài đặt của chủ hồ sơ (public đầy đủ; friends đầy đủ với bạn ACCEPTED, còn lại chỉ tên + avatar;
// private chỉ tên + avatar; hidden 404). Họ tên thật chỉ ra cho người khác khi hồ sơ đầy đủ VÀ chủ hồ sơ để hiển thị
// tên thật (leaderboard_display = name).
func (s *UserStatsService) GetPublicProfile(ctx context.Context, userID uuid.UUID, viewerID *uuid.UUID, viewerIsAdmin bool) (*dto.PublicProfileResponse, error) {
	row, err := s.repo.GetPublicProfile(ctx, userID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrPublicProfileNotFound
	}

	isSelf := viewerID != nil && *viewerID == userID
	hideFullName := false
	if !isSelf && !viewerIsAdmin {
		// Người ĐÃ chặn mình thì hồ sơ biến mất y hệt hồ sơ `hidden` (404): nếu hồ sơ công khai vẫn hiện trong khi
		// tìm kiếm và gửi lời mời đều giấu, người bị chặn suy ra được mình bị chặn (review vòng 2, NEW-6).
		if viewerID != nil && s.friendChecker != nil {
			blockedByOwner, err := s.friendChecker.IsBlockedBy(ctx, userID, *viewerID)
			if err != nil {
				return nil, err
			}
			if blockedByOwner {
				return nil, ErrPublicProfileNotFound
			}
		}
		privacy, err := s.loadOwnerPrivacy(userID)
		if err != nil {
			return nil, err
		}
		hideFullName = privacy.hidesFullName()
		switch privacy.visibility {
		case ProfileVisibilityPublic:
			// đầy đủ, đi tiếp
		case ProfileVisibilityHidden:
			return nil, ErrPublicProfileNotFound
		case ProfileVisibilityFriends:
			// Q12: chỉ bạn ACCEPTED xem đầy đủ. Phụ huynh/giáo viên/khách không phải bạn nên chỉ thấy tên + avatar.
			isFriend, err := s.viewerIsFriend(ctx, viewerID, userID)
			if err != nil {
				return nil, err
			}
			if !isFriend {
				return restrictedProfile(row), nil
			}
		default:
			// private và mọi giá trị không nhận ra: chỉ tên + avatar.
			return restrictedProfile(row), nil
		}
	}

	achievements, err := s.repo.GetPublicProfileAchievements(ctx, userID, 12)
	if err != nil {
		return nil, err
	}

	activity, err := s.repo.GetPublicProfileActivity(ctx, userID, 365)
	if err != nil {
		return nil, err
	}

	completedCourses, err := s.repo.GetPublicProfileCompletedCourses(ctx, userID, 12)
	if err != nil {
		return nil, err
	}

	achievementDTOs := make([]dto.PublicProfileAchievementDTO, 0, len(achievements))
	for _, achievement := range achievements {
		achievementDTOs = append(achievementDTOs, dto.PublicProfileAchievementDTO{
			ID:       achievement.ID,
			Name:     achievement.Name,
			IconURL:  achievement.IconURL,
			BadgeURL: achievement.BadgeURL,
			Category: achievement.Category,
			EarnedAt: achievement.EarnedAt,
		})
	}

	activityDTOs := make([]dto.PublicProfileActivityDTO, 0, len(activity))
	for _, item := range activity {
		activityDTOs = append(activityDTOs, dto.PublicProfileActivityDTO{
			Date:  item.Date.Format("2006-01-02"),
			Count: item.Count,
		})
	}

	weeklyMinutes, err := s.weeklyStudyMinutes(ctx, userID)
	if err != nil {
		return nil, err
	}

	completedCourseDTOs := make([]dto.PublicProfileCompletedCourseDTO, 0, len(completedCourses))
	for _, course := range completedCourses {
		completedCourseDTOs = append(completedCourseDTOs, dto.PublicProfileCompletedCourseDTO{
			ID:           course.ID,
			Title:        course.Title,
			ThumbnailURL: course.ThumbnailURL,
			CompletedAt:  course.CompletedAt,
		})
	}

	fullName := row.FullName
	if hideFullName {
		fullName = nil
	}
	level, levelProgress := model.LevelFromPoints(row.TotalPoints)
	return &dto.PublicProfileResponse{
		UserID:               row.UserID,
		UserName:             row.UserName,
		FullName:             fullName,
		AvatarURL:            row.AvatarURL,
		Bio:                  row.Bio,
		JoinedAt:             row.JoinedAt,
		FeaturedAchievements: achievementDTOs,
		Activity:             activityDTOs,
		CompletedCourses:     completedCourseDTOs,
		Stats: dto.UserStatsDTO{
			TotalPoints:           row.TotalPoints,
			Level:                 level,
			LevelProgress:         levelProgress,
			CurrentStreak:         row.CurrentStreak,
			LongestStreak:         row.LongestStreak,
			TotalCheckins:         row.TotalCheckins,
			AchievementCount:      row.AchievementCount,
			CoursesCompleted:      row.CoursesCompleted,
			LessonsCompleted:      row.LessonsCompleted,
			TotalStudyTimeMinutes: row.TotalStudyTimeMinutes,
			WeeklyStudyMinutes:    weeklyMinutes,
		},
	}, nil
}

// weeklyStudyMinutes: phút học của 7 ngày gần nhất theo ngày Việt Nam (phần tử cuối = hôm nay), từ active_seconds của các
// phiên học đã chốt — cùng nguồn và cùng cách tính (giây active / 60) với chuỗi "phút học" trong báo cáo phụ huynh.
func (s *UserStatsService) weeklyStudyMinutes(ctx context.Context, userID uuid.UUID) ([]int, error) {
	now := s.now().In(sessionDayZone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, sessionDayZone)
	from, to := today.AddDate(0, 0, -6), today.AddDate(0, 0, 1)
	sessions, err := s.repo.ListEndedStudySessions(ctx, userID, from, to)
	if err != nil {
		return nil, err
	}
	seconds := make([]int, 7)
	for _, sess := range sessions {
		at := sess.CreatedAt.In(sessionDayZone)
		day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, sessionDayZone)
		if i := int(day.Sub(from).Hours() / 24); i >= 0 && i < 7 {
			seconds[i] += sess.ActiveSeconds
		}
	}
	minutes := make([]int, 7)
	for i, sec := range seconds {
		minutes[i] = sec / 60
	}
	return minutes, nil
}
