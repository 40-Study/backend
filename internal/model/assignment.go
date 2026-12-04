package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"gorm.io/datatypes"
)

type AssignmentDifficulty string

const (
	DifficultyEasy   AssignmentDifficulty = "easy"
	DifficultyMedium AssignmentDifficulty = "medium"
	DifficultyHard   AssignmentDifficulty = "hard"
)

// Assignment - Bài tập trong buổi livestream (Live Assignment)
// Giáo viên giao real-time, thời gian ngắn, recap sau buổi học
// Khác với CourseExercise (bài tập khóa học - không giới hạn thời gian, block tiến trình)
type Assignment struct {
	BaseModel
	SessionID *uuid.UUID `gorm:"type:uuid;index" json:"session_id,omitempty"` // Nullable for homework

	Title       string               `gorm:"type:varchar(255);not null" json:"title"`
	Description string               `gorm:"type:text;not null" json:"description"`
	Difficulty  AssignmentDifficulty `gorm:"type:varchar(20);default:'medium'" json:"difficulty"`
	Language    pq.StringArray       `gorm:"type:text[];not null" json:"language"`
	StarterCode string               `gorm:"type:text" json:"starter_code"`
	TimeLimit   int                  `gorm:"default:2" json:"time_limit"`   // seconds per test case
	MemoryLimit int                  `gorm:"default:256" json:"memory_limit"` // MB

	// Live assignment specific
	DurationMins int        `gorm:"default:15" json:"duration_minutes"` // Thoi gian lam bai trong live
	IsPublished  bool       `gorm:"default:false;index" json:"is_published"`
	PublishedAt  *time.Time `gorm:"type:timestamptz" json:"published_at,omitempty"`
	StartTime    *time.Time `gorm:"type:timestamptz" json:"start_time,omitempty"` // Hen gio publish
	EndTime      *time.Time `gorm:"type:timestamptz" json:"end_time,omitempty"`   // Deadline
	// ClosedAt: giảng viên đóng bài sớm (POST /assignments/:id/close). Từ mốc này học viên không nộp được nữa (trừ người có
	// gia hạn riêng đã duyệt còn hiệu lực), bất kể end_time / nộp muộn. NULL = chưa đóng; mở lại (reopen) hoặc gia hạn cả
	// lớp (extend) đưa về NULL.
	ClosedAt *time.Time `gorm:"type:timestamptz" json:"closed_at,omitempty"`

	// Late submission settings
	AllowLateSubmission  bool `gorm:"default:false" json:"allow_late_submission"`
	LatePenaltyPercent   int  `gorm:"default:10" json:"late_penalty_percent"`    // VD: 10 = -10% per day
	MaxLateDays          int  `gorm:"default:3" json:"max_late_days"`
	GracePeriodMinutes   int  `gorm:"default:15" json:"grace_period_minutes"`    // 15 phut khong tinh muon

	// Recap - hien thi sau buoi live
	ShowInRecap bool `gorm:"default:true" json:"show_in_recap"`

	// Class-based homework (session_id nullable for homework)
	ClassID *uuid.UUID `gorm:"type:uuid;index" json:"class_id,omitempty"`
	Type    string     `gorm:"type:varchar(20);default:'live_coding';check:type IN ('live_coding','homework','project')" json:"type"`

	Session           *LivestreamSession `gorm:"foreignKey:SessionID" json:"-"`
	Class             *Class             `gorm:"foreignKey:ClassID" json:"-"`
	TestCases         []TestCase         `gorm:"foreignKey:AssignmentID;constraint:OnDelete:CASCADE" json:"test_cases,omitempty"`
	Submissions       []Submission       `gorm:"foreignKey:AssignmentID;constraint:OnDelete:CASCADE" json:"submissions,omitempty"`
	ExtensionRequests []ExtensionRequest `gorm:"foreignKey:AssignmentID;constraint:OnDelete:CASCADE" json:"-"`
}

func (Assignment) TableName() string {
	return "assignments"
}

type TestCase struct {
	BaseModel
	AssignmentID   uuid.UUID `gorm:"type:uuid;not null;index" json:"assignment_id"`
	Input          string    `gorm:"type:text;not null" json:"input"`
	ExpectedOutput string    `gorm:"type:text;not null" json:"expected_output"`
	IsHidden       bool      `gorm:"default:false" json:"is_hidden"`
	DisplayOrder   int       `gorm:"default:0" json:"display_order"`

	Assignment *Assignment `gorm:"foreignKey:AssignmentID" json:"-"`
}

func (TestCase) TableName() string {
	return "test_cases"
}

type SubmissionVerdict string

const (
	VerdictPending           SubmissionVerdict = "pending"
	VerdictAccepted          SubmissionVerdict = "accepted"
	VerdictWrongAnswer       SubmissionVerdict = "wrong_answer"
	VerdictCompilationError  SubmissionVerdict = "compilation_error"
	VerdictRuntimeError      SubmissionVerdict = "runtime_error"
	VerdictTimeLimitExceed   SubmissionVerdict = "time_limit_exceeded"
	VerdictMemoryLimitExceed SubmissionVerdict = "memory_limit_exceeded"
)

func (v SubmissionVerdict) String() string {
	return string(v)
}

type Submission struct {
	BaseModel
	AssignmentID    uuid.UUID         `gorm:"type:uuid;not null;index" json:"assignment_id"`
	UserID          uuid.UUID         `gorm:"type:uuid;not null;index" json:"user_id"`
	Language        string            `gorm:"type:varchar(50);not null" json:"language"`
	Code            string            `gorm:"type:text;not null" json:"code"`
	Verdict         SubmissionVerdict `gorm:"type:varchar(30);default:'pending'" json:"verdict"`
	ExecutionTime   int               `gorm:"default:0" json:"execution_time"`
	MemoryUsed      int               `gorm:"default:0" json:"memory_used"`
	TestCasesPassed int               `gorm:"default:0" json:"test_cases_passed"`
	TotalTestCases  int               `gorm:"default:0" json:"total_test_cases"`
	// Late submission: IsLate when submitted after end_time + grace period; LatePenaltyPercent is the
	// share taken off the score (late days x assignment.late_penalty_percent, at most 100).
	IsLate             bool `gorm:"default:false" json:"is_late"`
	// Score: 0..100, passed*100/total less the late penalty. Written with every verdict
	// (SubmissionRepository, submissionScoreExpr) and read as is by every screen.
	Score              int  `gorm:"default:0" json:"score"`
	LatePenaltyPercent int  `gorm:"default:0" json:"late_penalty_percent"`
	// CompileOutput: compiler output of a compilation_error, cut to 16000 bytes. Never runtime output.
	CompileOutput *string `gorm:"type:text" json:"compile_output,omitempty"`
	// TestResults: per-test results (dto.ContestCodeTestResult); hidden tests carry only number,
	// hidden, status and time.
	TestResults datatypes.JSON `gorm:"type:jsonb" json:"tests,omitempty"`
	// RegradeRequestedAt: bài nộp được đánh dấu chấm lại (giảng viên sửa test case hoặc bấm chấm lại). Verdict cũ giữ
	// nguyên tới khi có kết quả mới; job chấm lại xoá dấu sau khi chấm xong (xem service/assignment_manage_regrade.go).
	RegradeRequestedAt *time.Time `gorm:"type:timestamptz" json:"regrade_requested_at,omitempty"`

	Assignment *Assignment `gorm:"foreignKey:AssignmentID" json:"-"`
	User       *User       `gorm:"foreignKey:UserID" json:"-"`
}

// SubmissionScoreSQL: the stored score rule over a submissions row's own columns (passed*100/total less
// late_penalty_percent). Used once to backfill rows graded before the column existed.
const SubmissionScoreSQL = `CASE WHEN total_test_cases > 0 THEN (test_cases_passed * 100 / total_test_cases) * (100 - LEAST(GREATEST(late_penalty_percent, 0), 100)) / 100 ELSE 0 END`

func (Submission) TableName() string {
	return "submissions"
}
