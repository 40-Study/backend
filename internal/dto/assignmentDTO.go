package dto

import "github.com/google/uuid"

type CreateAssignmentDTO struct {
	SessionID   string   `json:"session_id" validate:"omitempty,uuid"` // nullable for homework
	ClassID     string   `json:"class_id" validate:"omitempty,uuid"`   // for homework
	Type        string   `json:"type" validate:"omitempty,oneof=live_coding homework project"`
	Title       string   `json:"title" validate:"required,min=3,max=255"`
	Description string   `json:"description" validate:"required"`
	Difficulty  string   `json:"difficulty" validate:"required,oneof=easy medium hard"`
	Language    []string `json:"language" validate:"required"`
	StarterCode string   `json:"starter_code"`
	TimeLimit   int      `json:"time_limit"`
	MemoryLimit int      `json:"memory_limit"`
	StartTime   *string  `json:"start_time"`
	EndTime     *string  `json:"end_time"`
	// Late submission settings
	// Omitted = default (10 %/day, 3 days, 15 minutes); an explicit 0 is stored as 0.
	AllowLateSubmission bool `json:"allow_late_submission"`
	LatePenaltyPercent  *int `json:"late_penalty_percent"`
	MaxLateDays         *int `json:"max_late_days"`
	GracePeriodMinutes  *int `json:"grace_period_minutes"`
}

// UpdateAssignmentDTO: PUT /assignments/:id (nil = giữ nguyên). Handler chạy validator (400 ERR_VALIDATION kèm errors).
type UpdateAssignmentDTO struct {
	Title       *string   `json:"title" validate:"omitempty,min=3,max=255"`
	Description *string   `json:"description"`
	Difficulty  *string   `json:"difficulty" validate:"omitempty,oneof=easy medium hard"`
	Language    *[]string `json:"language" validate:"omitempty,min=1"`
	StarterCode *string   `json:"starter_code"`
	TimeLimit   *int      `json:"time_limit"`
	MemoryLimit *int      `json:"memory_limit"`
	StartTime   *string   `json:"start_time"`
	EndTime     *string   `json:"end_time"`
	// Late submission settings (nil = unchanged; 0 is a real value).
	AllowLateSubmission *bool `json:"allow_late_submission"`
	LatePenaltyPercent  *int  `json:"late_penalty_percent"`
	MaxLateDays         *int  `json:"max_late_days"`
	GracePeriodMinutes  *int  `json:"grace_period_minutes"`
}

type AssignmentResponseDTO struct {
	ID           uuid.UUID  `json:"id"`
	SessionID    *uuid.UUID `json:"session_id,omitempty"`
	ClassID      *uuid.UUID `json:"class_id,omitempty"`
	// ClassName/CourseID: lớp của bài (lớp trực tiếp, hoặc lớp của phiên livestream) và khoá của lớp/phiên. Chỉ GET
	// /me/assignments điền; vắng khi không xác định được (vd lớp không gắn khoá).
	ClassName    *string    `json:"class_name,omitempty"`
	CourseID     *uuid.UUID `json:"course_id,omitempty"`
	// CourseName: tên khoá ứng với course_id (khoá đã xoá thì vắng). Chỉ GET /me/assignments điền.
	CourseName *string `json:"course_name,omitempty"`
	Type         string     `json:"type"`
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	Difficulty   string     `json:"difficulty"`
	Language     []string   `json:"language"`
	// AutoGrade (QA6 S6-01, contract C11): false khi mọi ngôn ngữ của bài đều máy chấm không chạy được (vd Dart): không có
	// "Chạy thử" và bài nộp ở "pending" chờ giảng viên chấm tay.
	AutoGrade    bool       `json:"auto_grade"`
	StarterCode  string     `json:"starter_code"`
	TimeLimit    int        `json:"time_limit"`
	MemoryLimit  int        `json:"memory_limit"`
	DurationMins int        `json:"duration_minutes"`
	IsPublished  bool       `json:"is_published"`
	PublishedAt  *string    `json:"published_at,omitempty"`
	StartTime    *string    `json:"start_time,omitempty"`
	EndTime      *string    `json:"end_time,omitempty"`
	// EffectiveEndTime / ExtensionUntil / HasExtension: hạn nộp CỦA NGƯỜI GỌI. Học viên được duyệt gia hạn riêng muộn hơn
	// end_time thì effective_end_time = extension_until và has_extension = true; còn lại effective_end_time = end_time.
	// Chỉ danh sách bài của học viên (GET /me/assignments, theo phiên/lớp) điền.
	EffectiveEndTime *string `json:"effective_end_time,omitempty"`
	ExtensionUntil   *string `json:"extension_until,omitempty"`
	HasExtension     bool    `json:"has_extension"`
	// ClosedAt: giảng viên đã đóng bài sớm từ mốc này (học viên không nộp được nữa). Vắng = chưa đóng.
	ClosedAt *string `json:"closed_at,omitempty"`
	ShowInRecap  bool       `json:"show_in_recap"`
	// Late submission settings
	AllowLateSubmission bool `json:"allow_late_submission"`
	LatePenaltyPercent  int  `json:"late_penalty_percent"`
	MaxLateDays         int  `json:"max_late_days"`
	GracePeriodMinutes  int  `json:"grace_period_minutes"`
	CreatedAt           string `json:"created_at"`
	// MySubmission (QA5 S5-02, contract C1): bài nộp mới nhất của NGƯỜI GỌI; null = chưa nộp. Chỉ được điền ở danh sách
	// theo phiên/lớp.
	MySubmission *MySubmissionDTO `json:"my_submission"`
	// StudentCount / SubmittedCount / NeedsGradingCount: chỉ GET /classes/:classId/assignments và chỉ với người quản lý
	// lớp (học viên không thấy số liệu của bạn cùng lớp). Sĩ số = học viên đang học; đã nộp = học viên đang học có bài nộp;
	// cần chấm = trong số đã nộp, người chưa có điểm của bài trong sổ điểm lớp (như cột "Chưa chấm" của màn chấm bài).
	StudentCount      *int64 `json:"student_count,omitempty"`
	SubmittedCount    *int64 `json:"submitted_count,omitempty"`
	NeedsGradingCount *int64 `json:"needs_grading_count,omitempty"`
}

// MySubmissionDTO: trạng thái bài nộp của người gọi. Status: "graded" khi đã có điểm (Score/MaxScore có giá trị),
// "submitted" khi đã nộp mà chưa có điểm (Score/MaxScore null).
type MySubmissionDTO struct {
	ID          uuid.UUID `json:"id"`
	Status      string    `json:"status"`
	Score       *float64  `json:"score"`
	MaxScore    *float64  `json:"max_score"`
	SubmittedAt string    `json:"submitted_at"`
}

type AssignmentListDTO struct {
	Data     []AssignmentResponseDTO `json:"data"`
	Total    int64                   `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
}

type CreateTestCaseDTO struct {
	Input          string `json:"input" validate:"required"`
	ExpectedOutput string `json:"expected_output" validate:"required"`
	IsHidden       bool   `json:"is_hidden"`
	DisplayOrder   int    `json:"display_order"`
}

// UpdateTestCaseDTO: PUT /assignments/:id/testcases/:tcId (nil = giữ nguyên; input / expected_output gửi thì không rỗng).
type UpdateTestCaseDTO struct {
	Input          *string `json:"input" validate:"omitempty,min=1"`
	ExpectedOutput *string `json:"expected_output" validate:"omitempty,min=1"`
	IsHidden       *bool   `json:"is_hidden"`
	DisplayOrder   *int    `json:"display_order" validate:"omitempty,min=0"`
}

type TestCaseResponseDTO struct {
	ID             uuid.UUID `json:"id"`
	AssignmentID   uuid.UUID `json:"assignment_id"`
	Input          string    `json:"input"`
	ExpectedOutput string    `json:"expected_output,omitempty"`
	IsHidden       bool      `json:"is_hidden"`
	DisplayOrder   int       `json:"display_order"`
}

type PublishAssignmentDTO struct {
	SessionID string `json:"session_id" validate:"required,uuid"`
}

type ImportTestCasesDTO struct {
	TestCases []CreateTestCaseDTO `json:"test_cases" validate:"required,min=1,dive"`
}

type SandboxResponseDTO struct {
	Assignment     AssignmentResponseDTO  `json:"assignment"`
	SampleTests    []TestCaseResponseDTO  `json:"sample_tests"`
	LastSubmission *SubmissionSnapshotDTO `json:"last_submission,omitempty"`
}

type SubmissionSnapshotDTO struct {
	ID              uuid.UUID `json:"id"`
	Language        string    `json:"language"`
	Code            string    `json:"code"`
	Verdict         string    `json:"verdict"`
	TestCasesPassed int       `json:"test_cases_passed"`
	TotalTestCases  int       `json:"total_test_cases"`
	Score           int       `json:"score"` // 0..100, late penalty applied
	// IsLate / LatePenaltyPercent: same as the submission DTO, so the sandbox can say why 4/4 scored 80.
	IsLate             bool `json:"is_late"`
	LatePenaltyPercent int  `json:"late_penalty_percent"`
	SubmittedAt     string    `json:"submitted_at"`
}
