package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// Hồ sơ học tập của MỘT học viên cho giảng viên: tổng quan + các tab Bài tập · Điểm danh · Điểm số · Tiến độ học · Đánh
// giá AI. Chỉ dữ liệu của các lớp người gọi quản lý mà học viên đang học (studentClassesInScope); class_id thu hẹp về một
// lớp. Học viên không thuộc lớp nào trong phạm vi -> 404 (không dò được id học viên).

// profileStudent: thông tin cơ bản (không có email/số điện thoại: ngoài phạm vi tính năng).
func (s *StudentInsightService) profileStudent(ctx context.Context, studentID uuid.UUID) (dto.InsightUserDTO, error) {
	var u model.User
	if err := s.db.WithContext(ctx).Select("id", "full_name", "user_name", "avatar_url").Take(&u, "id = ?", studentID).Error; err != nil {
		return dto.InsightUserDTO{}, errInsightStudentNotFound
	}
	return dto.InsightUserDTO{ID: u.ID, Name: insightName(u.FullName, u.UserName), UserName: u.UserName, AvatarURL: u.AvatarURL}, nil
}

// GetStudentProfile: GET /teachers/me/student-insights/:studentId — tab Tổng quan.
func (s *StudentInsightService) GetStudentProfile(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID) (*dto.StudentProfileOverviewDTO, error) {
	classes, err := s.studentClassesInScope(ctx, actorID, studentID, classID)
	if err != nil {
		return nil, err
	}
	student, err := s.profileStudent(ctx, studentID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	var rows []insightRow
	if err := s.db.WithContext(ctx).Raw(`WITH s AS (
  SELECT sc.student_id, sc.class_id, sc.enrolled_at FROM student_classes sc WHERE sc.student_id = @student AND sc.class_id IN @classes
 ), `+metricsCTE+`
 SELECT m.*, c.name AS class_name, c.status AS class_status, c.course_id, co.title AS course_title
 FROM m JOIN classes c ON c.id = m.class_id LEFT JOIN courses co ON co.id = c.course_id ORDER BY m.enrolled_at, m.class_id`,
		map[string]interface{}{"student": studentID, "classes": classes, "now": now}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load profile metrics: %w", err)
	}
	// Cảnh báo chỉ có ở lớp active (job không chạy lớp lưu trữ); lọc theo lớp ngay dưới (byClass chỉ đọc lớp của rows).
	alerts, err := s.ListAlerts(ctx, actorID, StudentAlertFilter{StudentID: &studentID, PageSize: 100})
	if err != nil {
		return nil, err
	}
	byClass := map[uuid.UUID][]dto.StudentAlertDTO{}
	for _, a := range alerts.Items {
		byClass[a.Class.ID] = append(byClass[a.Class.ID], a)
	}
	out := &dto.StudentProfileOverviewDTO{Student: student, Classes: []dto.StudentProfileClassDTO{}}
	for _, r := range rows {
		open := byClass[r.ClassID]
		if open == nil {
			open = []dto.StudentAlertDTO{}
		}
		out.Classes = append(out.Classes, dto.StudentProfileClassDTO{
			Class:       dto.InsightClassDTO{ID: r.ClassID, Name: r.ClassName, CourseID: r.CourseID, CourseTitle: r.CourseTitle},
			ClassStatus: r.ClassStatus, EnrolledAt: r.EnrolledAt, Metrics: metricsOf(r),
			AlertLevel: alertLevelForCount(r.OpenAlerts), OpenAlerts: open})
	}
	// Chuỗi ngày học là hoạt động toàn nền tảng của học viên: không đưa vào màn của tổ chức (phạm vi tổ chức).
	if _, scoped := insightOrgScopeOf(ctx); !scoped {
		streak, err := s.GetMyLearningStreak(ctx, studentID)
		if err != nil {
			return nil, err
		}
		out.Streak = *streak
	}
	parents, err := s.parentsOf(ctx, []uuid.UUID{studentID})
	if err != nil {
		return nil, err
	}
	out.Parents = parents[studentID]
	if out.Parents == nil {
		out.Parents = []dto.InsightParentDTO{}
	}
	out.HasParent = len(out.Parents) > 0
	return out, nil
}

// GetStudentAssignments: tab Bài tập — mọi bài đã công bố của các lớp, mới nhất trước, kèm trạng thái nộp của học viên.
func (s *StudentInsightService) GetStudentAssignments(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID, page, pageSize int) (*dto.StudentProfileAssignmentsDTO, error) {
	classes, err := s.studentClassesInScope(ctx, actorID, studentID, classID)
	if err != nil {
		return nil, err
	}
	page, pageSize = utils.NormalizePagination(page, pageSize)
	var rows []struct {
		AssignmentID    uuid.UUID
		Title           string
		Type            string
		ClassID         uuid.UUID
		ClassName       string
		CourseID        *uuid.UUID
		CourseTitle     *string
		Deadline        *time.Time
		EnrolledAt      time.Time
		Submissions     int
		OnTime          int
		BestScore       *int
		LastSubmittedAt *time.Time
		LastVerdict     *string
		Total           int64
	}
	if err := s.db.WithContext(ctx).Raw(`WITH `+classAssignmentsCTE+`
 SELECT ca.id AS assignment_id, ca.title, ca.type, ca.class_id, c.name AS class_name, c.course_id, co.title AS course_title,
  ca.end_time AS deadline, sc.enrolled_at,
  COUNT(sb.id) AS submissions, COUNT(sb.id) FILTER (WHERE NOT sb.is_late) AS on_time,
  MAX(sb.score) FILTER (WHERE sb.verdict <> 'pending') AS best_score, MAX(sb.created_at) AS last_submitted_at,
  (SELECT sb2.verdict FROM submissions sb2 WHERE sb2.assignment_id = ca.id AND sb2.user_id = @student AND sb2.deleted_at IS NULL
   ORDER BY sb2.created_at DESC LIMIT 1) AS last_verdict,
  COUNT(*) OVER () AS total
 FROM ca JOIN student_classes sc ON sc.class_id = ca.class_id AND sc.student_id = @student
 JOIN classes c ON c.id = ca.class_id LEFT JOIN courses co ON co.id = c.course_id
 LEFT JOIN submissions sb ON sb.assignment_id = ca.id AND sb.user_id = @student AND sb.deleted_at IS NULL
 GROUP BY ca.id, ca.title, ca.type, ca.class_id, ca.end_time, ca.ord, c.name, c.course_id, co.title, sc.enrolled_at
 ORDER BY ca.ord DESC, ca.id LIMIT @limit OFFSET @offset`,
		map[string]interface{}{"classes": classes, "student": studentID, "limit": pageSize, "offset": (page - 1) * pageSize}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load student assignments: %w", err)
	}
	now := s.now()
	out := &dto.StudentProfileAssignmentsDTO{Items: []dto.StudentProfileAssignmentDTO{}, Page: page, PageSize: pageSize}
	for _, r := range rows {
		out.Total = r.Total
		status := "pending"
		switch {
		case r.Submissions > 0 && r.OnTime > 0:
			status = "submitted"
		case r.Submissions > 0:
			status = "late"
		case r.Deadline != nil && !r.Deadline.After(r.EnrolledAt):
			status = "not_required"
		case r.Deadline != nil && r.Deadline.Before(now):
			status = "missed"
		}
		out.Items = append(out.Items, dto.StudentProfileAssignmentDTO{AssignmentID: r.AssignmentID, Title: r.Title, Type: r.Type,
			Class:    dto.InsightClassDTO{ID: r.ClassID, Name: r.ClassName, CourseID: r.CourseID, CourseTitle: r.CourseTitle},
			Deadline: r.Deadline, Status: status, Submissions: r.Submissions, BestScore: r.BestScore,
			LastSubmittedAt: r.LastSubmittedAt, LastVerdict: r.LastVerdict})
	}
	return out, nil
}

// GetStudentAttendance: tab Điểm danh — các buổi đã tới ngày (gồm buổi huỷ, để giảng viên thấy đủ lịch), trạng thái điểm
// danh và đơn xin phép vắng của học viên cho từng buổi. summary đếm trên mọi buổi của các lớp (không chỉ trang hiện tại).
func (s *StudentInsightService) GetStudentAttendance(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID, page, pageSize int) (*dto.StudentProfileAttendanceDTO, error) {
	classes, err := s.studentClassesInScope(ctx, actorID, studentID, classID)
	if err != nil {
		return nil, err
	}
	page, pageSize = utils.NormalizePagination(page, pageSize)
	today := learningDayOf(s.now())
	db := s.db.WithContext(ctx)
	var rows []struct {
		SessionID     uuid.UUID
		SessionNumber int
		Topic         *string
		Date          string
		StartTime     string
		EndTime       string
		SessionStatus string
		ClassID       uuid.UUID
		ClassName     string
		CourseID      *uuid.UUID
		CourseTitle   *string
		Attendance    *string
		LateMinutes   *int
		Total         int64
	}
	if err := db.Raw(`SELECT cs.id AS session_id, cs.session_number, cs.topic, to_char(cs.date, 'YYYY-MM-DD') AS date,
  to_char(cs.start_time, 'HH24:MI') AS start_time, to_char(cs.end_time, 'HH24:MI') AS end_time, cs.status AS session_status,
  c.id AS class_id, c.name AS class_name, c.course_id, co.title AS course_title, sa.status AS attendance, sa.late_minutes,
  COUNT(*) OVER () AS total
 FROM class_sessions cs JOIN classes c ON c.id = cs.class_id LEFT JOIN courses co ON co.id = c.course_id
 LEFT JOIN session_attendances sa ON sa.session_id = cs.id AND sa.student_id = @student
 WHERE cs.class_id IN @classes AND cs.deleted_at IS NULL AND cs.date <= CAST(@today AS date)
 ORDER BY cs.date DESC, cs.start_time DESC, cs.id LIMIT @limit OFFSET @offset`,
		map[string]interface{}{"classes": classes, "student": studentID, "today": today, "limit": pageSize, "offset": (page - 1) * pageSize}).
		Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load student attendance: %w", err)
	}
	sessionIDs := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		sessionIDs = append(sessionIDs, r.SessionID)
	}
	requests := map[uuid.UUID][]dto.StudentProfileAbsenceRequestDTO{}
	if len(sessionIDs) > 0 {
		var reqs []model.AbsenceRequest
		if err := db.Where("student_user_id = ? AND session_id IN ?", studentID, sessionIDs).Order("created_at").Find(&reqs).Error; err != nil {
			return nil, fmt.Errorf("load absence requests: %w", err)
		}
		for _, r := range reqs {
			requests[r.SessionID] = append(requests[r.SessionID], dto.StudentProfileAbsenceRequestDTO{ID: r.ID, Status: r.Status,
				Reason: r.Reason, RequesterRole: r.RequesterRole, CreatedAt: r.CreatedAt, ReviewedAt: r.ReviewedAt, ReviewNote: r.ReviewNote})
		}
	}
	var sum struct{ Attended, Absent, Excused int }
	if err := db.Raw(`SELECT COUNT(*) FILTER (WHERE sa.status IN ('present', 'late')) AS attended,
  COUNT(*) FILTER (WHERE sa.status = 'absent') AS absent, COUNT(*) FILTER (WHERE sa.status = 'excused') AS excused
 FROM session_attendances sa JOIN class_sessions cs ON cs.id = sa.session_id AND cs.deleted_at IS NULL AND cs.status <> 'cancelled'
 WHERE sa.student_id = ? AND cs.class_id IN ?`, studentID, classes).Scan(&sum).Error; err != nil {
		return nil, fmt.Errorf("summarise attendance: %w", err)
	}
	out := &dto.StudentProfileAttendanceDTO{Items: []dto.StudentProfileSessionDTO{}, Page: page, PageSize: pageSize,
		Summary: dto.StudentMetricsDTO{Attended: sum.Attended, Absent: sum.Absent, Excused: sum.Excused,
			AttendanceRate: percent1(sum.Attended, sum.Attended+sum.Absent)}}
	for _, r := range rows {
		out.Total = r.Total
		att := "not_recorded"
		if r.Attendance != nil {
			att = *r.Attendance
		}
		late := 0
		if r.LateMinutes != nil {
			late = *r.LateMinutes
		}
		reqs := requests[r.SessionID]
		if reqs == nil {
			reqs = []dto.StudentProfileAbsenceRequestDTO{}
		}
		out.Items = append(out.Items, dto.StudentProfileSessionDTO{SessionID: r.SessionID, SessionNumber: r.SessionNumber, Topic: r.Topic,
			Date: r.Date, StartTime: r.StartTime, EndTime: r.EndTime, SessionStatus: r.SessionStatus,
			Class:      dto.InsightClassDTO{ID: r.ClassID, Name: r.ClassName, CourseID: r.CourseID, CourseTitle: r.CourseTitle},
			Attendance: att, LateMinutes: late, AbsenceRequests: reqs})
	}
	return out, nil
}

// GetStudentGrades: tab Điểm số — sổ điểm của học viên ở từng lớp (điểm từng cột + điểm tổng kết nếu đã tính).
func (s *StudentInsightService) GetStudentGrades(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID) (*dto.StudentProfileGradesDTO, error) {
	classes, err := s.studentClassesInScope(ctx, actorID, studentID, classID)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	infos, err := s.classInfos(ctx, classes)
	if err != nil {
		return nil, err
	}
	var grades []model.Grade
	if err := db.Where("student_id = ? AND class_id IN ?", studentID, classes).Order("graded_at, id").Find(&grades).Error; err != nil {
		return nil, fmt.Errorf("load grades: %w", err)
	}
	var finals []model.FinalGrade
	if err := db.Where("student_id = ? AND class_id IN ?", studentID, classes).Find(&finals).Error; err != nil {
		return nil, fmt.Errorf("load final grades: %w", err)
	}
	byClass := map[uuid.UUID]*dto.StudentProfileGradebookDTO{}
	out := &dto.StudentProfileGradesDTO{Classes: []dto.StudentProfileGradebookDTO{}}
	for _, id := range classes {
		byClass[id] = &dto.StudentProfileGradebookDTO{Class: infos[id], Grades: []dto.StudentProfileGradeDTO{}}
	}
	for _, g := range grades {
		gb := byClass[g.ClassID]
		gb.Grades = append(gb.Grades, dto.StudentProfileGradeDTO{ID: g.ID, ColumnID: g.ColumnID, Title: g.Title, GradeType: string(g.GradeType),
			Score: decimalFloat(g.Score), MaxScore: decimalFloat(g.MaxScore), Weight: decimalFloat(g.Weight), GradedAt: g.GradedAt, Feedback: g.Feedback})
	}
	for _, f := range finals {
		fg := &dto.StudentProfileFinalGradeDTO{WeightedAverage: decimalFloat(f.WeightedAverage), LetterGrade: f.LetterGrade, Rank: f.Rank,
			Status: f.Status, FinalizedAt: f.FinalizedAt}
		if f.GPA != nil {
			v := decimalFloat(*f.GPA)
			fg.GPA = &v
		}
		byClass[f.ClassID].FinalGrade = fg
	}
	for _, id := range classes {
		out.Classes = append(out.Classes, *byClass[id])
	}
	return out, nil
}

func decimalFloat(d decimal.Decimal) float64 {
	f, _ := d.Float64()
	return f
}

func (s *StudentInsightService) classInfos(ctx context.Context, classes []uuid.UUID) (map[uuid.UUID]dto.InsightClassDTO, error) {
	var rows []struct {
		ID          uuid.UUID
		Name        string
		CourseID    *uuid.UUID
		CourseTitle *string
	}
	if err := s.db.WithContext(ctx).Raw(`SELECT c.id, c.name, c.course_id, co.title AS course_title FROM classes c
  LEFT JOIN courses co ON co.id = c.course_id WHERE c.id IN ?`, classes).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load classes: %w", err)
	}
	out := make(map[uuid.UUID]dto.InsightClassDTO, len(rows))
	for _, r := range rows {
		out[r.ID] = dto.InsightClassDTO{ID: r.ID, Name: r.Name, CourseID: r.CourseID, CourseTitle: r.CourseTitle}
	}
	return out, nil
}

// GetStudentProgress: tab Tiến độ học — ghi danh của học viên vào khoá của các lớp (tiến độ bài, thời gian xem video).
// Phạm vi tổ chức: chỉ khoá THUỘC tổ chức (courses.organization_id = tổ chức). Lớp của tổ chức gắn khoá cá nhân của giảng viên
// không làm lộ tiến độ khoá cá nhân đó; chưa có cột organization_id (ORG-1.1 chưa vào) thì tab rỗng.
func (s *StudentInsightService) GetStudentProgress(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID) (*dto.StudentProfileProgressDTO, error) {
	classes, err := s.studentClassesInScope(ctx, actorID, studentID, classID)
	if err != nil {
		return nil, err
	}
	out := &dto.StudentProfileProgressDTO{Courses: []dto.StudentProfileCourseProgressDTO{}}
	courseFilter, args := "", []interface{}{studentID, classes}
	if org, scoped := insightOrgScopeOf(ctx); scoped {
		has, err := s.hasCourseOrgColumn(ctx)
		if err != nil {
			return nil, err
		}
		if !has {
			return out, nil
		}
		courseFilter = " AND co.organization_id = ?"
		args = append(args, org)
	}
	var rows []struct {
		CourseID           uuid.UUID
		CourseTitle        string
		ProgressPercentage float64
		CompletedLessons   int
		TotalLessons       int
		VideoWatchedSecs   int
		TimeSpentSecs      int
		EnrolledAt         time.Time
		LastAccessedAt     *time.Time
		CompletedAt        *time.Time
	}
	if err := s.db.WithContext(ctx).Raw(`SELECT e.course_id, co.title AS course_title, e.progress_percentage::float8 AS progress_percentage,
  e.completed_lessons, e.total_lessons, e.enrolled_at, e.last_accessed_at, e.completed_at,
  COALESCE((SELECT SUM(lp.video_watched_seconds) FROM lesson_progress lp WHERE lp.enrollment_id = e.id AND lp.deleted_at IS NULL), 0) AS video_watched_secs,
  COALESCE((SELECT SUM(lp.time_spent_seconds) FROM lesson_progress lp WHERE lp.enrollment_id = e.id AND lp.deleted_at IS NULL), 0) AS time_spent_secs
 FROM enrollments e JOIN courses co ON co.id = e.course_id
 WHERE e.user_id = ? AND e.deleted_at IS NULL
  AND e.course_id IN (SELECT c.course_id FROM classes c WHERE c.id IN ? AND c.course_id IS NOT NULL)`+courseFilter+`
 ORDER BY e.enrolled_at`, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load course progress: %w", err)
	}
	for _, r := range rows {
		out.Courses = append(out.Courses, dto.StudentProfileCourseProgressDTO{CourseID: r.CourseID, CourseTitle: r.CourseTitle,
			ProgressPercentage: r.ProgressPercentage, CompletedLessons: r.CompletedLessons, TotalLessons: r.TotalLessons,
			VideoWatchedSecs: r.VideoWatchedSecs, TimeSpentSecs: r.TimeSpentSecs, EnrolledAt: r.EnrolledAt,
			LastAccessedAt: r.LastAccessedAt, CompletedAt: r.CompletedAt})
	}
	return out, nil
}

// GetStudentEvaluations: tab Đánh giá AI — bản đánh giá của buổi live thuộc các lớp và bài video thuộc khoá của các lớp,
// mới nhất trước. Ghi chú riêng của phụ huynh (parent_note) không trả cho giảng viên.
func (s *StudentInsightService) GetStudentEvaluations(ctx context.Context, actorID, studentID uuid.UUID, classID *uuid.UUID, page, pageSize int) (*dto.StudentProfileEvaluationsDTO, error) {
	classes, err := s.studentClassesInScope(ctx, actorID, studentID, classID)
	if err != nil {
		return nil, err
	}
	page, pageSize = utils.NormalizePagination(page, pageSize)
	var rows []struct {
		model.SessionEvaluation
		Total int64
	}
	// Bài video theo khoá (class_id NULL) là việc học khoá của học viên, không gắn với tổ chức: phạm vi tổ chức chỉ lấy đánh giá
	// buổi của lớp.
	byCourse := ` OR (se.class_id IS NULL
   AND se.course_id IN (SELECT c.course_id FROM classes c WHERE c.id IN @classes AND c.course_id IS NOT NULL))`
	if _, scoped := insightOrgScopeOf(ctx); scoped {
		byCourse = ""
	}
	if err := s.db.WithContext(ctx).Raw(`SELECT se.*, COUNT(*) OVER () AS total FROM session_evaluations se
 WHERE se.student_id = @student AND (se.class_id IN @classes`+byCourse+`)
 ORDER BY se.created_at DESC, se.id LIMIT @limit OFFSET @offset`,
		map[string]interface{}{"student": studentID, "classes": classes, "limit": pageSize, "offset": (page - 1) * pageSize}).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("load evaluations: %w", err)
	}
	out := &dto.StudentProfileEvaluationsDTO{Items: []dto.StudentProfileEvaluationDTO{}, Page: page, PageSize: pageSize}
	for _, r := range rows {
		out.Total = r.Total
		analysis := json.RawMessage(r.AIAnalysisJSON)
		if len(analysis) == 0 {
			analysis = json.RawMessage("{}")
		}
		out.Items = append(out.Items, dto.StudentProfileEvaluationDTO{ID: r.ID, SourceType: r.SourceType, SessionTitle: r.SessionTitle,
			ContextTitle: r.ContextTitle, ClassID: r.ClassID, CourseID: r.CourseID, OverallScore: r.OverallScore, FocusScore: r.FocusScore,
			EngagementScore: r.EngagementScore, ComprehensionScore: r.ComprehensionScore, DisciplineScore: r.DisciplineScore,
			PerformanceBand: r.PerformanceBand, RiskLevel: r.RiskLevel, AIAnalysis: analysis, SessionStartedAt: r.SessionStartedAt,
			CreatedAt: r.CreatedAt})
	}
	return out, nil
}
