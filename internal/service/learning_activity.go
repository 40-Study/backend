package service

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/dto"
)

// Chuỗi ngày học dùng cho cảnh báo "không học" và nhắc học kiểu Duolingo.
//
// "Học" trong một ngày (giờ Việt Nam) = có ít nhất MỘT trong các hoạt động sau, lấy từ dữ liệu sẵn có (không thêm hook
// ghi nào vào luồng học):
//   - mở/học một bài của khoá: lesson_progress.last_accessed_at (bài đã bắt đầu, status khác not_started) hoặc
//     lesson_progress.completed_at;
//   - mở trình phát bài học: learning_sessions.created_at;
//   - nộp bài tập (live/homework/project): submissions.created_at;
//   - vào buổi học trực tuyến: participants.joined_at (vào phòng live);
//   - có mặt hoặc đi muộn ở một buổi học của lớp: session_attendances (present/late) theo ngày của buổi.
//
// Đã chốt với chủ sản phẩm (04/12): "học" = tiến độ bài/video, nộp bài tập, tham gia buổi học; KHÔNG tính làm quiz riêng lẻ,
// KHÔNG có đóng băng chuỗi.
//
// Đây là NGUỒN DUY NHẤT của con số chuỗi ngày học: /student/learning-streak, /gamification/streak/me, hồ sơ công khai
// (stats.current_streak/longest_streak, cũng là nguồn của tổng quan con trong màn phụ huynh) đều đọc từ đây. Bảng
// user_streaks chỉ còn giữ lượt đóng băng (freeze_count) và mốc thưởng, không còn là nguồn của con số hiển thị.

// learningActivities: nhãn các hoạt động được tính (trả cho client giải thích).
var learningActivities = []string{"lesson_progress", "learning_session", "submission", "live_session_join", "class_attendance"}

const (
	// learningStreakLookbackDays: cửa sổ đọc cho màn chuỗi của học viên (chuỗi dài hơn được tính tới đúng mức trần này).
	learningStreakLookbackDays = 400
	// inactivityLookbackDays: cửa sổ đọc cho job (cảnh báo không học + nhắc học). Nghỉ lâu hơn cửa sổ thì coi như chưa học
	// trong cửa sổ và lùi về mốc ngày vào lớp (xem effectiveLastActive).
	inactivityLookbackDays = 90
)

// learningDayOf: ngày VN (YYYY-MM-DD) của thời điểm at.
func learningDayOf(at time.Time) string { return at.In(vnZone).Format(streakDateLayout) }

// vnDayStart: 0h ngày VN `day` (YYYY-MM-DD) dưới dạng thời điểm tuyệt đối.
func vnDayStart(day string) time.Time {
	t, _ := time.ParseInLocation(streakDateLayout, day, vnZone)
	return t
}

func addDays(day string, n int) string {
	return vnDayStart(day).AddDate(0, 0, n).Format(streakDateLayout)
}

// learningActivityDays: các ngày VN có hoạt động học của từng học viên trong [today - lookback, today], giảm dần, không
// trùng. Một câu cho cả danh sách học viên (không N+1).
func learningActivityDays(ctx context.Context, db *gorm.DB, studentIDs []uuid.UUID, today string, lookback int) (map[uuid.UUID][]string, error) {
	out := make(map[uuid.UUID][]string, len(studentIDs))
	if len(studentIDs) == 0 {
		return out, nil
	}
	sinceDay := addDays(today, -lookback)
	type row struct {
		StudentID uuid.UUID
		Day       string
	}
	var rows []row
	err := db.WithContext(ctx).Raw(`SELECT DISTINCT a.student_id, to_char(a.d, 'YYYY-MM-DD') AS day FROM (
  SELECT lp.user_id AS student_id, (lp.last_accessed_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date AS d FROM lesson_progress lp
   WHERE lp.user_id IN @ids AND lp.deleted_at IS NULL AND lp.status <> 'not_started' AND lp.last_accessed_at >= @since
  UNION ALL
  SELECT lp.user_id, (lp.completed_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date FROM lesson_progress lp
   WHERE lp.user_id IN @ids AND lp.deleted_at IS NULL AND lp.completed_at >= @since
  UNION ALL
  SELECT ls.user_id, (ls.created_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date FROM learning_sessions ls
   WHERE ls.user_id IN @ids AND ls.created_at >= @since
  UNION ALL
  SELECT sb.user_id, (sb.created_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date FROM submissions sb
   WHERE sb.user_id IN @ids AND sb.deleted_at IS NULL AND sb.created_at >= @since
  UNION ALL
  SELECT pt.user_id, (pt.joined_at AT TIME ZONE 'Asia/Ho_Chi_Minh')::date FROM participants pt
   WHERE pt.user_id IN @ids AND pt.deleted_at IS NULL AND pt.joined_at >= @since
  UNION ALL
  SELECT sa.student_id, cs.date FROM session_attendances sa JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL
   WHERE sa.student_id IN @ids AND sa.status IN ('present', 'late') AND cs.date >= CAST(@sinceDay AS date)
 ) a WHERE a.d <= CAST(@today AS date)
 ORDER BY a.student_id, day DESC`,
		map[string]interface{}{"ids": studentIDs, "since": vnDayStart(sinceDay), "sinceDay": sinceDay, "today": today}).Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("load learning activity days: %w", err)
	}
	for _, r := range rows {
		out[r.StudentID] = append(out[r.StudentID], r.Day)
	}
	return out, nil
}

// learningStreak: kết quả tính chuỗi từ danh sách ngày học (giảm dần).
type learningStreak struct {
	current, longest int
	last             string // "" = không học ngày nào trong cửa sổ
	activeToday      bool
}

// streakFromDays (hàm thuần): chuỗi hiện tại = số ngày liên tiếp kết thúc ở HÔM NAY hoặc HÔM QUA (hôm nay chưa học thì
// chuỗi vẫn còn tới hết ngày, như Duolingo); nghỉ trọn một ngày thì chuỗi về 0. days phải giảm dần, không trùng.
func streakFromDays(days []string, today string) learningStreak {
	var st learningStreak
	if len(days) == 0 {
		return st
	}
	st.last = days[0]
	st.activeToday = days[0] == today
	run := 1
	for i := 1; i <= len(days); i++ {
		if i < len(days) && daysBetween(days[i], days[i-1]) == 1 {
			run++
			continue
		}
		if run > st.longest {
			st.longest = run
		}
		if st.current == 0 && i-run == 0 && daysBetween(days[0], today) <= 1 {
			st.current = run
		}
		run = 1
	}
	return st
}

// inactiveDaysSince: số ngày từ last tới today (0 = hôm nay đã học).
func inactiveDaysSince(last, today string) int {
	if last == "" {
		return 0
	}
	return daysBetween(last, today)
}

// Mức nhắc học theo số ngày nghỉ (đã chốt): 1-2 nhẹ nhàng, từ 3 mạnh hơn.
const (
	reminderStageNone   = "none"
	reminderStageGentle = "gentle"
	reminderStageStrong = "strong"
)

func reminderStageFor(inactiveDays int) string {
	switch {
	case inactiveDays <= 0:
		return reminderStageNone
	case inactiveDays <= 2:
		return reminderStageGentle
	default:
		return reminderStageStrong
	}
}

func learningStreakDTO(st learningStreak, days []string, today string) dto.LearningStreakDTO {
	out := dto.LearningStreakDTO{CurrentStreak: st.current, LongestStreak: st.longest, ActiveToday: st.activeToday,
		ReminderStage: reminderStageNone, Activities: learningActivities}
	if st.last != "" {
		last := st.last
		inactive := inactiveDaysSince(last, today)
		out.LastActiveDate, out.InactiveDays = &last, &inactive
		out.ReminderStage = reminderStageFor(inactive)
	}
	out.AtRisk = st.current > 0 && !st.activeToday
	active := make(map[string]bool, len(days))
	for _, d := range days {
		active[d] = true
	}
	for i := 6; i >= 0; i-- {
		d := addDays(today, -i)
		out.Last7Days = append(out.Last7Days, dto.LearningDayDTO{Date: d, Active: active[d]})
	}
	return out
}

// loadLearningStreak đọc ngày học của một học viên và tính chuỗi theo ngày VN của `now`. Trả cả danh sách ngày và "hôm
// nay" để người gọi dựng 7 ngày gần nhất.
func loadLearningStreak(ctx context.Context, db *gorm.DB, studentID uuid.UUID, now time.Time) (st learningStreak, days []string, today string, err error) {
	today = learningDayOf(now)
	byStudent, err := learningActivityDays(ctx, db, []uuid.UUID{studentID}, today, learningStreakLookbackDays)
	if err != nil {
		return learningStreak{}, nil, today, err
	}
	return streakFromDays(byStudent[studentID], today), byStudent[studentID], today, nil
}

// NewLearningStreakLookup: hàm tra (chuỗi hiện tại, chuỗi dài nhất) từ nguồn hoạt động học, để lớp repository (hồ sơ công
// khai) dùng chung nguồn mà không phải import service.
func NewLearningStreakLookup(db *gorm.DB, now func() time.Time) func(ctx context.Context, userID uuid.UUID) (int, int, error) {
	return func(ctx context.Context, userID uuid.UUID) (int, int, error) {
		st, _, _, err := loadLearningStreak(ctx, db, userID, now())
		return st.current, st.longest, err
	}
}

// GetMyLearningStreak: GET /student/learning-streak — chuỗi ngày học của chính học viên.
func (s *StudentInsightService) GetMyLearningStreak(ctx context.Context, studentID uuid.UUID) (*dto.LearningStreakDTO, error) {
	st, days, today, err := loadLearningStreak(ctx, s.db, studentID, s.now())
	if err != nil {
		return nil, err
	}
	out := learningStreakDTO(st, days, today)
	return &out, nil
}
