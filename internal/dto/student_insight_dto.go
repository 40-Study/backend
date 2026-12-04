package dto

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ===== Ngưỡng cảnh báo =====

// AlertThresholdValuesDTO: giá trị ngưỡng ở MỘT cấp. Trường null/vắng = kế thừa cấp trên (PUT ghi thay toàn bộ dòng của
// cấp đó, nên gửi null để bỏ ghi đè một trường).
type AlertThresholdValuesDTO struct {
	AbsentEnabled           *bool `json:"absent_enabled"`
	AbsentConsecutive       *int  `json:"absent_consecutive" validate:"omitempty,min=1,max=20"`
	MissedEnabled           *bool `json:"missed_enabled"`
	MissedConsecutive       *int  `json:"missed_consecutive" validate:"omitempty,min=1,max=20"`
	ScoreDropEnabled        *bool `json:"score_drop_enabled"`
	ScoreDropPercent        *int  `json:"score_drop_percent" validate:"omitempty,min=5,max=100"`
	ScoreWindow             *int  `json:"score_window" validate:"omitempty,min=2,max=10"`
	InactiveEnabled         *bool `json:"inactive_enabled"`
	InactiveDays            *int  `json:"inactive_days" validate:"omitempty,min=2,max=60"`
	AINeedsAttentionEnabled *bool `json:"ai_needs_attention_enabled"`
	NoParentEnabled         *bool `json:"no_parent_enabled"`
}

// EffectiveAlertThresholdsDTO: ngưỡng đã gộp đủ (không còn null).
type EffectiveAlertThresholdsDTO struct {
	AbsentEnabled           bool `json:"absent_enabled"`
	AbsentConsecutive       int  `json:"absent_consecutive"`
	MissedEnabled           bool `json:"missed_enabled"`
	MissedConsecutive       int  `json:"missed_consecutive"`
	ScoreDropEnabled        bool `json:"score_drop_enabled"`
	ScoreDropPercent        int  `json:"score_drop_percent"`
	ScoreWindow             int  `json:"score_window"`
	InactiveEnabled         bool `json:"inactive_enabled"`
	InactiveDays            int  `json:"inactive_days"`
	AINeedsAttentionEnabled bool `json:"ai_needs_attention_enabled"`
	NoParentEnabled         bool `json:"no_parent_enabled"`
}

// AlertThresholdsResponseDTO: một cấp ngưỡng. values = dòng của chính cấp này (null = chưa ghi đè); inherited = giá trị
// cấp này sẽ nhận nếu không ghi đè gì; effective = giá trị đang áp; sources = cấp quyết định từng trường
// (default | teacher | class | student).
type AlertThresholdsResponseDTO struct {
	Scope     string                      `json:"scope"`
	TeacherID *uuid.UUID                  `json:"teacher_id,omitempty"`
	ClassID   *uuid.UUID                  `json:"class_id,omitempty"`
	StudentID *uuid.UUID                  `json:"student_id,omitempty"`
	Values    AlertThresholdValuesDTO     `json:"values"`
	Inherited EffectiveAlertThresholdsDTO `json:"inherited"`
	Effective EffectiveAlertThresholdsDTO `json:"effective"`
	Sources   map[string]string           `json:"sources"`
	Defaults  EffectiveAlertThresholdsDTO `json:"defaults"`
	UpdatedAt *time.Time                  `json:"updated_at,omitempty"`
}

// ===== Cảnh báo =====

type InsightUserDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	UserName  string    `json:"user_name"`
	AvatarURL *string   `json:"avatar_url,omitempty"`
}

type InsightParentDTO struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	AvatarURL    *string   `json:"avatar_url,omitempty"`
	Relationship string    `json:"relationship"`
}

type InsightClassDTO struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	CourseID    *uuid.UUID `json:"course_id,omitempty"`
	CourseTitle *string    `json:"course_title,omitempty"`
}

type StudentAlertDTO struct {
	ID     uuid.UUID `json:"id"`
	Signal string    `json:"signal"`
	// StudentAlertLevel / StudentOpenAlerts: mức và số cảnh báo đang mở của học viên trong lớp này (high >= 2, medium = 1).
	StudentAlertLevel string             `json:"student_alert_level"`
	StudentOpenAlerts int                `json:"student_open_alerts"`
	Status            string             `json:"status"`
	Reason            string             `json:"reason"`
	Metadata          json.RawMessage    `json:"metadata"`
	DetectedAt        time.Time          `json:"detected_at"`
	EvaluatedAt       time.Time          `json:"evaluated_at"`
	ResolvedAt        *time.Time         `json:"resolved_at,omitempty"`
	ResolutionReason  *string            `json:"resolution_reason,omitempty"`
	DismissedAt       *time.Time         `json:"dismissed_at,omitempty"`
	DismissedBy       *uuid.UUID         `json:"dismissed_by,omitempty"`
	DismissNote       *string            `json:"dismiss_note,omitempty"`
	Student           InsightUserDTO     `json:"student"`
	Class             InsightClassDTO    `json:"class"`
	Parents           []InsightParentDTO `json:"parents"`
}

type StudentAlertListDTO struct {
	Items    []StudentAlertDTO `json:"items"`
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
	// BySignal / ByLevel: số cảnh báo theo từng tín hiệu / mức của học viên trên CÙNG bộ lọc (chưa áp signal/level).
	BySignal map[string]int64 `json:"by_signal"`
	ByLevel  map[string]int64 `json:"by_level"`
}

type DismissStudentAlertDTO struct {
	Note *string `json:"note" validate:"omitempty,max=500"`
}

type StudentAlertRecomputeDTO struct {
	ClassID uuid.UUID `json:"class_id"`
	Opened  int       `json:"opened"`
	Updated int       `json:"updated"`
	Closed  int       `json:"closed"`
}

// ===== Danh sách học viên kèm chỉ số =====

type StudentMetricsDTO struct {
	// AttendanceRate: (có mặt + đi muộn) / (có mặt + đi muộn + vắng) trên các buổi đã điểm danh, phần trăm 0-100 (1 chữ
	// số thập phân); buổi "có phép" (excused) không tính. null khi chưa có buổi nào được điểm danh.
	AttendanceRate *float64 `json:"attendance_rate"`
	Attended       int      `json:"attended_sessions"`
	Absent         int      `json:"absent_sessions"`
	Excused        int      `json:"excused_sessions"`
	// SubmissionRate: số bài đã nộp / số bài đã hết hạn (hạn sau ngày vào lớp), phần trăm 0-100. null khi chưa có bài nào hết hạn.
	SubmissionRate *float64 `json:"submission_rate"`
	DueAssignments int      `json:"due_assignments"`
	Submitted      int      `json:"submitted_assignments"`
	// AvgScore: trung bình điểm cao nhất của từng bài đã chấm (0-100). null khi chưa có bài được chấm.
	AvgScore    *float64 `json:"avg_score"`
	GradedCount int      `json:"graded_assignments"`
}

type StudentInsightRowDTO struct {
	Student        InsightUserDTO    `json:"student"`
	Class          InsightClassDTO   `json:"class"`
	EnrolledAt     time.Time         `json:"enrolled_at"`
	Metrics        StudentMetricsDTO `json:"metrics"`
	AlertLevel     string            `json:"alert_level"` // high (>= 2 cảnh báo mở) | medium (1) | none
	OpenAlerts     int               `json:"open_alerts"`
	Signals        []string          `json:"signals"`
	LastActiveDate *string           `json:"last_active_date"`
	InactiveDays   *int              `json:"inactive_days"`
	CurrentStreak  int               `json:"current_streak"`
	HasParent      bool              `json:"has_parent"`
}

type StudentInsightListDTO struct {
	Items    []StudentInsightRowDTO `json:"items"`
	Total    int64                  `json:"total"`
	Page     int                    `json:"page"`
	PageSize int                    `json:"page_size"`
}

// ===== Chuỗi ngày học =====

type LearningDayDTO struct {
	Date   string `json:"date"`
	Active bool   `json:"active"`
}

type LearningStreakDTO struct {
	CurrentStreak  int     `json:"current_streak"`
	LongestStreak  int     `json:"longest_streak"`
	LastActiveDate *string `json:"last_active_date"`
	// InactiveDays: số ngày từ ngày học gần nhất tới hôm nay (0 = hôm nay đã học). null khi chưa từng học.
	InactiveDays *int `json:"inactive_days"`
	ActiveToday  bool `json:"active_today"`
	// AtRisk: chuỗi còn (>0) nhưng hôm nay chưa học — học trước hết ngày để giữ chuỗi.
	AtRisk bool `json:"at_risk"`
	// ReminderStage: none | gentle (nghỉ 1-2 ngày) | strong (nghỉ 3 ngày trở lên).
	ReminderStage string           `json:"reminder_stage"`
	Last7Days     []LearningDayDTO `json:"last_7_days"`
	// Activities: các hoạt động được tính là "học" (để client giải thích cho người dùng).
	Activities []string `json:"activities"`
}

// ===== Hồ sơ học tập =====

type StudentProfileClassDTO struct {
	Class       InsightClassDTO   `json:"class"`
	ClassStatus string            `json:"class_status"`
	EnrolledAt  time.Time         `json:"enrolled_at"`
	Metrics     StudentMetricsDTO `json:"metrics"`
	AlertLevel  string            `json:"alert_level"`
	OpenAlerts  []StudentAlertDTO `json:"open_alerts"`
}

type StudentProfileOverviewDTO struct {
	Student   InsightUserDTO           `json:"student"`
	Classes   []StudentProfileClassDTO `json:"classes"`
	Streak    LearningStreakDTO        `json:"streak"`
	Parents   []InsightParentDTO       `json:"parents"`
	HasParent bool                     `json:"has_parent"`
}

type StudentProfileAssignmentDTO struct {
	AssignmentID uuid.UUID       `json:"assignment_id"`
	Title        string          `json:"title"`
	Type         string          `json:"type"`
	Class        InsightClassDTO `json:"class"`
	Deadline     *time.Time      `json:"deadline"`
	// Status: submitted | late (nộp sau hạn) | missed (hết hạn, chưa nộp) | pending (chưa tới hạn, chưa nộp) | not_required (hạn trước ngày vào lớp)
	Status          string     `json:"status"`
	Submissions     int        `json:"submissions"`
	BestScore       *int       `json:"best_score"`
	LastSubmittedAt *time.Time `json:"last_submitted_at"`
	LastVerdict     *string    `json:"last_verdict"`
}

type StudentProfileAssignmentsDTO struct {
	Items    []StudentProfileAssignmentDTO `json:"items"`
	Total    int64                         `json:"total"`
	Page     int                           `json:"page"`
	PageSize int                           `json:"page_size"`
}

type StudentProfileAbsenceRequestDTO struct {
	ID            uuid.UUID  `json:"id"`
	Status        string     `json:"status"`
	Reason        string     `json:"reason"`
	RequesterRole string     `json:"requester_role"`
	CreatedAt     time.Time  `json:"created_at"`
	ReviewedAt    *time.Time `json:"reviewed_at,omitempty"`
	ReviewNote    *string    `json:"review_note,omitempty"`
}

type StudentProfileSessionDTO struct {
	SessionID     uuid.UUID       `json:"session_id"`
	SessionNumber int             `json:"session_number"`
	Topic         *string         `json:"topic,omitempty"`
	Date          string          `json:"date"`
	StartTime     string          `json:"start_time"`
	EndTime       string          `json:"end_time"`
	SessionStatus string          `json:"session_status"`
	Class         InsightClassDTO `json:"class"`
	// Attendance: present | late | absent | excused | not_recorded
	Attendance      string                            `json:"attendance"`
	LateMinutes     int                               `json:"late_minutes"`
	AbsenceRequests []StudentProfileAbsenceRequestDTO `json:"absence_requests"`
}

type StudentProfileAttendanceDTO struct {
	Summary  StudentMetricsDTO          `json:"summary"`
	Items    []StudentProfileSessionDTO `json:"items"`
	Total    int64                      `json:"total"`
	Page     int                        `json:"page"`
	PageSize int                        `json:"page_size"`
}

type StudentProfileGradeDTO struct {
	ID        uuid.UUID  `json:"id"`
	ColumnID  *uuid.UUID `json:"column_id,omitempty"`
	Title     string     `json:"title"`
	GradeType string     `json:"grade_type"`
	Score     float64    `json:"score"`
	MaxScore  float64    `json:"max_score"`
	Weight    float64    `json:"weight"`
	GradedAt  time.Time  `json:"graded_at"`
	Feedback  *string    `json:"feedback,omitempty"`
}

type StudentProfileFinalGradeDTO struct {
	WeightedAverage float64    `json:"weighted_average"`
	LetterGrade     *string    `json:"letter_grade,omitempty"`
	GPA             *float64   `json:"gpa,omitempty"`
	Rank            *int       `json:"rank,omitempty"`
	Status          string     `json:"status"`
	FinalizedAt     *time.Time `json:"finalized_at,omitempty"`
}

type StudentProfileGradebookDTO struct {
	Class      InsightClassDTO              `json:"class"`
	Grades     []StudentProfileGradeDTO     `json:"grades"`
	FinalGrade *StudentProfileFinalGradeDTO `json:"final_grade"`
}

type StudentProfileGradesDTO struct {
	Classes []StudentProfileGradebookDTO `json:"classes"`
}

type StudentProfileCourseProgressDTO struct {
	CourseID           uuid.UUID  `json:"course_id"`
	CourseTitle        string     `json:"course_title"`
	ProgressPercentage float64    `json:"progress_percentage"`
	CompletedLessons   int        `json:"completed_lessons"`
	TotalLessons       int        `json:"total_lessons"`
	VideoWatchedSecs   int        `json:"video_watched_seconds"`
	TimeSpentSecs      int        `json:"time_spent_seconds"`
	EnrolledAt         time.Time  `json:"enrolled_at"`
	LastAccessedAt     *time.Time `json:"last_accessed_at"`
	CompletedAt        *time.Time `json:"completed_at"`
}

type StudentProfileProgressDTO struct {
	Courses []StudentProfileCourseProgressDTO `json:"courses"`
}

type StudentProfileEvaluationDTO struct {
	ID                 uuid.UUID       `json:"id"`
	SourceType         string          `json:"source_type"`
	SessionTitle       string          `json:"session_title"`
	ContextTitle       string          `json:"context_title"`
	ClassID            *uuid.UUID      `json:"class_id,omitempty"`
	CourseID           *uuid.UUID      `json:"course_id,omitempty"`
	OverallScore       int             `json:"overall_score"`
	FocusScore         *int            `json:"focus_score"`
	EngagementScore    *int            `json:"engagement_score"`
	ComprehensionScore *int            `json:"comprehension_score"`
	DisciplineScore    *int            `json:"discipline_score"`
	PerformanceBand    string          `json:"performance_band"`
	RiskLevel          string          `json:"risk_level"`
	AIAnalysis         json.RawMessage `json:"ai_analysis"`
	SessionStartedAt   time.Time       `json:"session_started_at"`
	CreatedAt          time.Time       `json:"created_at"`
}

type StudentProfileEvaluationsDTO struct {
	Items    []StudentProfileEvaluationDTO `json:"items"`
	Total    int64                         `json:"total"`
	Page     int                           `json:"page"`
	PageSize int                           `json:"page_size"`
}
