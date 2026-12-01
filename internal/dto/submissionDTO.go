package dto

import "github.com/google/uuid"

type CreateSubmissionDTO struct {
	AssignmentID string `json:"assignment_id" validate:"required,uuid"`
	UserID       string `json:"user_id" validate:"required,uuid"`
	Language     string `json:"language" validate:"required"`
	Code         string `json:"code" validate:"required"`
}

type SubmissionUserDTO struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
	// FullName để màn chấm bài hiện họ tên thay vì tên đăng nhập; trống khi người dùng chưa nhập họ tên.
	FullName string `json:"full_name,omitempty"`
}

type SubmissionResponseDTO struct {
	ID              uuid.UUID          `json:"id"`
	AssignmentID    uuid.UUID          `json:"assignment_id"`
	UserID          uuid.UUID          `json:"user_id"`
	User            *SubmissionUserDTO `json:"user,omitempty"`
	Language        string             `json:"language"`
	Code            string             `json:"code"`
	Verdict         string             `json:"verdict"`
	Score           int                `json:"score"`
	ExecutionTime   int                `json:"execution_time"`
	MemoryUsed      int                `json:"memory_used"`
	TestCasesPassed int                `json:"test_cases_passed"`
	TotalTestCases  int                `json:"total_test_cases"`
	// IsLate / LatePenaltyPercent: see model.Submission. Score already has the penalty applied.
	IsLate             bool   `json:"is_late"`
	LatePenaltyPercent int    `json:"late_penalty_percent"`
	// CompileOutput / Tests: see model.Submission (optional, absent before grading).
	CompileOutput string                  `json:"compile_output,omitempty"`
	Tests         []ContestCodeTestResult `json:"tests,omitempty"`
	CreatedAt     string                  `json:"created_at"`
}

type SubmissionListDTO struct {
	Data     []SubmissionResponseDTO `json:"data"`
	Total    int64                   `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
}

type Judge0SubmissionDTO struct {
	EnableNetwork  bool    `json:"enable_network"`
	SourceCode     string  `json:"source_code"`
	LanguageID     int     `json:"language_id"`
	Stdin          string  `json:"stdin"`
	ExpectedOutput string  `json:"expected_output,omitempty"`
	CPUTimeLimit   float64 `json:"cpu_time_limit"`
	MemoryLimit    int     `json:"memory_limit"`
	Base64Encoded  bool    `json:"base64_encoded,omitempty"`
}

type Judge0ResponseDTO struct {
	Token         string          `json:"token"`
	Stdout        string          `json:"stdout"`
	Stderr        string          `json:"stderr"`
	CompileOutput string          `json:"compile_output"`
	Message       string          `json:"message"`
	Status        Judge0StatusDTO `json:"status"`
	Time          string          `json:"time"`
	WallTime      string          `json:"wall_time"`
	Memory        int             `json:"memory"`
	ExitCode      *int            `json:"exit_code"`
	// MemoryExceeded is derived by the backend (Judge0 1.13 has no memory-limit status): the run died
	// at or over its memory limit.
	MemoryExceeded bool `json:"-"`
}

type Judge0StatusDTO struct {
	ID          int    `json:"id"`
	Description string `json:"description"`
}

type RunCodeDTO struct {
	AssignmentID string `json:"assignment_id" validate:"required,uuid"`
	Language     string `json:"language" validate:"required"`
	Code         string `json:"code" validate:"required"`
}

type RunCodeResponseDTO struct {
	Output   string `json:"output"`
	Error    string `json:"error,omitempty"`
	Verdict  string `json:"verdict"`
	ExecTime int    `json:"exec_time"`
	MemUsed  int    `json:"mem_used"`
}

type RunCustomCodeDTO struct {
	AssignmentID string `json:"assignment_id" validate:"required,uuid"`
	Language     string `json:"language" validate:"required"`
	Code         string `json:"code" validate:"required"`
	CustomInput  string `json:"custom_input" validate:"required"`
}

// ExecuteCodeDTO - For free sandbox execution without assignment
type ExecuteCodeDTO struct {
	Language string `json:"language" validate:"required"`
	Code     string `json:"code" validate:"required"`
	Stdin    string `json:"stdin"`
}

type ExecuteCodeResponseDTO struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Error  string `json:"error,omitempty"`
	// ExitCode is the program's own exit code: 0 when stopped at the time limit or never ran
	// (compilation error), 137 when killed for memory.
	ExitCode int `json:"exit_code"`
	// StatusID is the Judge0 status (3 ran normally, 5 time limit, 6 compilation error, 7-12 runtime
	// error). Verdict names the outcome: ACCEPTED, TIME_LIMIT, MEMORY_LIMIT, COMPILATION_ERROR, RUNTIME_ERROR.
	StatusID int    `json:"status_id"`
	Verdict  string `json:"verdict"`
	Time     string `json:"time"`
	Memory   int    `json:"memory"`
}
