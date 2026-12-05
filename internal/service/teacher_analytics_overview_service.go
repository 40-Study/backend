package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

const (
	TeacherOverviewDefaultMonths = 6
	TeacherOverviewMaxMonths     = 12

	teacherOverviewTopClasses    = 8
	teacherOverviewRecentAssigns = 8
	teacherOverviewTopLessons    = 8
	teacherOverviewQuizBandCount = 5
	teacherOverviewMonthLayout   = "2006-01"
	teacherOverviewDateLayout    = "2006-01-02"
)

var teacherOverviewQuizLabels = [teacherOverviewQuizBandCount]string{"0-20", "20-40", "40-60", "60-80", "80-100"}

var teacherOverviewLoc = func() *time.Location {
	if loc, err := time.LoadLocation("Asia/Ho_Chi_Minh"); err == nil {
		return loc
	}
	return time.FixedZone("ICT", 7*3600)
}()

// TeacherAnalyticsOverviewService dựng dữ liệu cho trang Thống kê của giảng viên: chỉ dữ liệu của chính họ.
type TeacherAnalyticsOverviewService struct {
	repo *repository.TeacherAnalyticsOverviewRepository
	now  func() time.Time
}

func NewTeacherAnalyticsOverviewService(repo *repository.TeacherAnalyticsOverviewRepository) *TeacherAnalyticsOverviewService {
	return &TeacherAnalyticsOverviewService{repo: repo, now: time.Now}
}

// ClampTeacherOverviewMonths: số tháng hợp lệ 1..12; ngoài khoảng (hoặc 0) rơi về mặc định/giới hạn.
func ClampTeacherOverviewMonths(months int) int {
	switch {
	case months <= 0:
		return TeacherOverviewDefaultMonths
	case months > TeacherOverviewMaxMonths:
		return TeacherOverviewMaxMonths
	}
	return months
}

func overviewRatio(num, den int64) *float64 {
	if den <= 0 {
		return nil
	}
	v := float64(num) / float64(den)
	return &v
}

// Overview trả số liệu của `months` tháng gần nhất (tháng hiện tại tính là tháng cuối), mốc đầu là 0h ngày 1 của tháng đầu theo giờ Việt Nam.
func (s *TeacherAnalyticsOverviewService) Overview(ctx context.Context, teacherID uuid.UUID, months int) (*dto.TeacherAnalyticsOverviewResponse, error) {
	months = ClampTeacherOverviewMonths(months)
	now := s.now().In(teacherOverviewLoc)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, teacherOverviewLoc).AddDate(0, -(months - 1), 0)
	fromDate, toDate := first.Format(teacherOverviewDateLayout), now.Format(teacherOverviewDateLayout)

	out := &dto.TeacherAnalyticsOverviewResponse{Months: months, From: fromDate, To: toDate}
	monthKeys := make([]string, months)
	for i := range monthKeys {
		monthKeys[i] = first.AddDate(0, i, 0).Format(teacherOverviewMonthLayout)
	}

	var err error
	if out.Summary.ClassCount, err = s.repo.ClassCount(ctx, teacherID); err != nil {
		return nil, err
	}
	if err = s.fillEnrollment(ctx, out, teacherID, first, monthKeys); err != nil {
		return nil, err
	}
	if err = s.fillAttendance(ctx, out, teacherID, fromDate, toDate); err != nil {
		return nil, err
	}
	if err = s.fillAssignments(ctx, out, teacherID, first); err != nil {
		return nil, err
	}
	if err = s.fillQuiz(ctx, out, teacherID, first); err != nil {
		return nil, err
	}
	if err = s.fillRevenue(ctx, out, teacherID, first, monthKeys); err != nil {
		return nil, err
	}
	return out, s.fillTopLessons(ctx, out, teacherID, first)
}

func (s *TeacherAnalyticsOverviewService) fillEnrollment(ctx context.Context, out *dto.TeacherAnalyticsOverviewResponse, teacherID uuid.UUID, from time.Time, monthKeys []string) error {
	before, rows, err := s.repo.NewStudentsByMonth(ctx, teacherID, from)
	if err != nil {
		return err
	}
	byMonth := map[string]int64{}
	for _, r := range rows {
		byMonth[r.Month] = r.Count
	}
	total := before
	out.EnrollmentTrend = make([]dto.TeacherOverviewEnrollmentMonth, 0, len(monthKeys))
	for _, m := range monthKeys {
		total += byMonth[m]
		out.EnrollmentTrend = append(out.EnrollmentTrend, dto.TeacherOverviewEnrollmentMonth{Month: m, NewStudents: byMonth[m], Cumulative: total})
	}
	out.Summary.TotalStudents = total
	return nil
}

func (s *TeacherAnalyticsOverviewService) fillAttendance(ctx context.Context, out *dto.TeacherAnalyticsOverviewResponse, teacherID uuid.UUID, fromDate, toDate string) error {
	rows, err := s.repo.AttendanceByClass(ctx, teacherID, fromDate, toDate, teacherOverviewTopClasses)
	if err != nil {
		return err
	}
	out.AttendanceByClass = make([]dto.TeacherOverviewAttendanceClass, 0, len(rows))
	for _, r := range rows {
		out.AttendanceByClass = append(out.AttendanceByClass, dto.TeacherOverviewAttendanceClass{
			ClassID: r.ClassID.String(), ClassName: r.ClassName, Present: r.Present, Late: r.Late, Absent: r.Absent, Excused: r.Excused,
			Rate: overviewRatio(r.Present+r.Late, r.Present+r.Late+r.Absent),
		})
	}
	totals, err := s.repo.AttendanceTotals(ctx, teacherID, fromDate, toDate)
	if err != nil {
		return err
	}
	out.Summary.AttendanceRate = overviewRatio(totals.Present+totals.Late, totals.Present+totals.Late+totals.Absent)
	out.Summary.SessionsCompleted, err = s.repo.CompletedSessions(ctx, teacherID, fromDate, toDate)
	return err
}

func (s *TeacherAnalyticsOverviewService) fillAssignments(ctx context.Context, out *dto.TeacherAnalyticsOverviewResponse, teacherID uuid.UUID, from time.Time) error {
	rows, err := s.repo.RecentAssignments(ctx, teacherID, from, teacherOverviewRecentAssigns)
	if err != nil {
		return err
	}
	out.AssignmentSubmitted = make([]dto.TeacherOverviewAssignment, 0, len(rows))
	for _, r := range rows {
		missing := r.Students - r.Submitted
		if missing < 0 {
			missing = 0
		}
		out.AssignmentSubmitted = append(out.AssignmentSubmitted, dto.TeacherOverviewAssignment{
			AssignmentID: r.AssignmentID.String(), Title: r.Title, ClassName: r.ClassName, Students: r.Students,
			Submitted: r.Submitted, OnTime: r.Submitted - r.Late, Late: r.Late, Missing: missing,
		})
	}
	t, err := s.repo.AssignmentTotals(ctx, teacherID, from)
	if err != nil {
		return err
	}
	out.Summary.SubmissionRate = overviewRatio(t.Submitted, t.Students)
	out.Summary.OnTimeRate = overviewRatio(t.Submitted-t.Late, t.Submitted)
	return nil
}

func (s *TeacherAnalyticsOverviewService) fillQuiz(ctx context.Context, out *dto.TeacherAnalyticsOverviewResponse, teacherID uuid.UUID, from time.Time) error {
	rows, err := s.repo.QuizScoreBuckets(ctx, teacherID, from)
	if err != nil {
		return err
	}
	out.QuizScores.Buckets = make([]dto.TeacherOverviewScoreBand, teacherOverviewQuizBandCount)
	for i := range out.QuizScores.Buckets {
		out.QuizScores.Buckets[i].Label = teacherOverviewQuizLabels[i]
	}
	var attempts, passed int64
	var sum float64
	for _, r := range rows {
		if r.Bucket >= 0 && r.Bucket < teacherOverviewQuizBandCount {
			out.QuizScores.Buckets[r.Bucket].Count += r.Count
		}
		attempts += r.Count
		passed += r.Passed
		sum += r.Sum
	}
	out.QuizScores.Attempts = attempts
	out.Summary.QuizAttempts = attempts
	if attempts > 0 {
		avg := sum / float64(attempts)
		out.QuizScores.AveragePercent = &avg
		out.Summary.QuizAveragePercent = &avg
		out.QuizScores.PassRate = overviewRatio(passed, attempts)
	}
	return nil
}

func (s *TeacherAnalyticsOverviewService) fillRevenue(ctx context.Context, out *dto.TeacherAnalyticsOverviewResponse, teacherID uuid.UUID, from time.Time, monthKeys []string) error {
	rows, err := s.repo.RevenueByMonth(ctx, teacherID, from)
	if err != nil {
		return err
	}
	byMonth := map[string]repository.TeacherOverviewRevenueRow{}
	for _, r := range rows {
		byMonth[r.Month] = r
	}
	out.RevenueByMonth = make([]dto.TeacherOverviewRevenueMonth, 0, len(monthKeys))
	for _, m := range monthKeys {
		r := byMonth[m]
		net := r.Gross - r.Fee
		out.Summary.RevenueNet += net
		out.RevenueByMonth = append(out.RevenueByMonth, dto.TeacherOverviewRevenueMonth{Month: m, Gross: r.Gross, PlatformFee: r.Fee, Net: net, Orders: r.Orders})
	}
	return nil
}

func (s *TeacherAnalyticsOverviewService) fillTopLessons(ctx context.Context, out *dto.TeacherAnalyticsOverviewResponse, teacherID uuid.UUID, from time.Time) error {
	rows, err := s.repo.TopLessons(ctx, teacherID, from, teacherOverviewTopLessons)
	if err != nil {
		return err
	}
	out.TopLessons = make([]dto.TeacherOverviewTopLesson, 0, len(rows))
	for _, r := range rows {
		out.TopLessons = append(out.TopLessons, dto.TeacherOverviewTopLesson{
			LessonID: r.LessonID.String(), Title: r.Title, CourseTitle: r.CourseTitle, Viewers: r.Viewers, Views: r.Views,
			Completed: r.Completed, AvgWatchedPct: r.AvgWatchedPct,
		})
	}
	return nil
}
