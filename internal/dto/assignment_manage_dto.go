package dto

import (
	"time"

	"github.com/google/uuid"
)

// Quản lý bài tập của giảng viên: trang "Việc cần làm", danh sách bài có lọc, thống kê một bài, danh sách học viên của bài,
// nhắc nộp, chốt điểm hàng loạt, gia hạn/đóng/nhân bản, chấm lại, gia hạn từng học viên. Mọi thời điểm là RFC3339 (UTC).

// TeacherAssignmentRef: thông tin tối thiểu của một bài để client dựng dòng / link.
type TeacherAssignmentRef struct {
	ID        uuid.UUID  `json:"id"`
	Title     string     `json:"title"`
	Type      string     `json:"type"`
	Kind      string     `json:"kind"`
	Status    string     `json:"status"`
	ClassID   *uuid.UUID `json:"class_id,omitempty"`
	ClassName *string    `json:"class_name,omitempty"`
	SessionID *uuid.UUID `json:"session_id,omitempty"`
	StartTime *time.Time `json:"start_time,omitempty"`
	EndTime   *time.Time `json:"end_time,omitempty"`
	ClosedAt  *time.Time `json:"closed_at,omitempty"`
}

// AssignmentStatsRef: phần assignment của GET /assignments/:id/stats. CanWrite: người gọi có quyền GHI trên bài
// (authorizeWrite: CanManage, admin, hoặc chủ tổ chức của lớp khi lớp không khoá phí sàn) — thống kê chỉ cần quyền đọc nên
// quản trị tổ chức không phải chủ xem được với can_write=false.
type AssignmentStatsRef struct {
	TeacherAssignmentRef
	CanWrite bool `json:"can_write"`
}

// TeacherAssignmentItem: một dòng của danh sách bài (GET /teacher/assignments) và của các nhóm việc cần làm.
type TeacherAssignmentItem struct {
	TeacherAssignmentRef
	IsPublished bool      `json:"is_published"`
	CreatedAt   time.Time `json:"created_at"`
	// Luật hạn nộp của bài: cho nộp muộn, số ngày nộp muộn tối đa (null = không giới hạn ngày; chỉ có nghĩa khi cho nộp
	// muộn), ân hạn (phút).
	AllowLateSubmission bool `json:"allow_late_submission"`
	MaxLateDays         *int `json:"max_late_days"`
	GracePeriodMinutes  int  `json:"grace_period_minutes"`
	// ZeroGradeAllowed: POST /assignments/:id/zero-grades sẽ không bị chặn bởi luật thời gian (bài đã công bố và hết cửa sổ
	// nộp bài chung); tính tại generated_at / lúc trả lời. Không xét quyền sổ điểm hay hạn riêng của từng học viên.
	ZeroGradeAllowed bool `json:"zero_grade_allowed"`
	// CanWrite: người gọi có quyền GHI trên bài (nhắc, gia hạn, đóng, chốt điểm, cho 0 điểm, sửa bài...). Nút "Cho 0 điểm" =
	// zero_grade_allowed && can_write.
	CanWrite          bool  `json:"can_write"`
	StudentCount      int64 `json:"student_count"`
	SubmittedCount    int64 `json:"submitted_count"`
	NotSubmittedCount int64 `json:"not_submitted_count"`
	// UnresolvedMissingCount: chưa nộp, chưa có điểm của bài (vd chưa cho 0 điểm), không có gia hạn riêng còn hiệu lực.
	UnresolvedMissingCount int64 `json:"unresolved_missing_count"`
	AwaitingFinalization   int64 `json:"awaiting_finalization_count"`
	NeedsManualGrading     int64 `json:"needs_manual_grading_count"`
	FinalizedCount         int64 `json:"finalized_count"`
	StuckPendingCount      int64 `json:"stuck_pending_count"`
	JudgeErrorCount        int64 `json:"judge_error_count"`
	PendingExtensionCount  int64 `json:"pending_extension_count"`
}

// TeacherAssignmentListDTO: GET /teacher/assignments.
type TeacherAssignmentListDTO struct {
	Items    []TeacherAssignmentItem `json:"items"`
	Total    int64                   `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
}

// TodoBucket: một nhóm việc. Count là tổng số mục (không bị cắt theo limit), Items tối đa limit mục.
type TodoBucket[T any] struct {
	Count int64 `json:"count"`
	Items []T   `json:"items"`
}

// TodoExtensionItem: một yêu cầu gia hạn đang chờ duyệt.
type TodoExtensionItem struct {
	RequestID      uuid.UUID  `json:"request_id"`
	AssignmentID   uuid.UUID  `json:"assignment_id"`
	AssignmentName string     `json:"assignment_title"`
	ClassID        *uuid.UUID `json:"class_id,omitempty"`
	ClassName      *string    `json:"class_name,omitempty"`
	StudentID      uuid.UUID  `json:"student_id"`
	StudentName    string     `json:"student_name"`
	Reason         string     `json:"reason"`
	RequestedDays  int        `json:"requested_days"`
	RequestedUntil *time.Time `json:"requested_until,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// TeacherTodoDTO: GET /teacher/assignments/todo.
type TeacherTodoDTO struct {
	GeneratedAt time.Time `json:"generated_at"`
	// Scope: "me" (mặc định) hoặc "org". scope=org: badge_count = 0, tổng việc ở org_badge_count.
	Scope                string                            `json:"scope"`
	BadgeCount           int64                             `json:"badge_count"`
	OrgBadgeCount        *int64                            `json:"org_badge_count,omitempty"`
	PendingExtensions    TodoBucket[TodoExtensionItem]     `json:"pending_extensions"`
	AwaitingFinalization TodoBucket[TeacherAssignmentItem] `json:"awaiting_finalization"`
	OverdueMissing       TodoBucket[TeacherAssignmentItem] `json:"overdue_missing"`
	DueSoon              TodoBucket[TeacherAssignmentItem] `json:"due_soon"`
	StuckSubmissions     TodoBucket[TeacherAssignmentItem] `json:"stuck_submissions"`
	Unpublished          TodoBucket[TeacherAssignmentItem] `json:"unpublished"`
}

// TeacherTodoCountDTO: GET /teacher/assignments/todo/count (badge menu).
type TeacherTodoCountDTO struct {
	Scope                string `json:"scope"`
	BadgeCount           int64  `json:"badge_count"`
	OrgBadgeCount        *int64 `json:"org_badge_count,omitempty"`
	PendingExtensions    int64  `json:"pending_extensions"`
	AwaitingFinalization int64  `json:"awaiting_finalization"`
	OverdueMissing       int64  `json:"overdue_missing"`
	StuckSubmissions     int64  `json:"stuck_submissions"`
	DueSoon              int64  `json:"due_soon"`
	Unpublished          int64  `json:"unpublished"`
}

// RosterSubmissionDTO: bài nộp mới nhất của một học viên.
type RosterSubmissionDTO struct {
	ID              uuid.UUID `json:"id"`
	Language        string    `json:"language"`
	Verdict         string    `json:"verdict"`
	Score           int       `json:"score"`
	TestCasesPassed int       `json:"test_cases_passed"`
	TotalTestCases  int       `json:"total_test_cases"`
	IsLate          bool      `json:"is_late"`
	SubmittedAt     time.Time `json:"submitted_at"`
	Regrading       bool      `json:"regrading"`
}

// RosterGradeDTO: điểm của bài trong sổ điểm lớp.
type RosterGradeDTO struct {
	ID       uuid.UUID `json:"id"`
	Score    float64   `json:"score"`
	MaxScore float64   `json:"max_score"`
	IsFinal  bool      `json:"is_final"`
	// AutoZero: điểm 0 do "Cho 0 điểm" tạo (hoàn tác được tới khi chốt).
	AutoZero bool `json:"auto_zero"`
}

// RosterExtensionDTO: yêu cầu gia hạn gần nhất của học viên.
type RosterExtensionDTO struct {
	ID             uuid.UUID  `json:"id"`
	Status         string     `json:"status"`
	RequestedUntil *time.Time `json:"requested_until,omitempty"`
	ApprovedUntil  *time.Time `json:"approved_until,omitempty"`
	// ActiveUntil: hạn riêng hiệu lực = approved_until muộn nhất trong các yêu cầu ĐÃ DUYỆT (yêu cầu mới nhất có thể đang chờ).
	ActiveUntil *time.Time `json:"active_until,omitempty"`
}

// RosterRowDTO: một học viên đang học lớp của bài.
type RosterRowDTO struct {
	StudentID      uuid.UUID            `json:"student_id"`
	StudentName    string               `json:"student_name"`
	UserName       string               `json:"user_name"`
	AvatarURL      *string              `json:"avatar_url,omitempty"`
	State          string               `json:"state"`
	Attempts       int                  `json:"attempts"`
	Submission     *RosterSubmissionDTO `json:"latest_submission,omitempty"`
	Grade          *RosterGradeDTO      `json:"grade,omitempty"`
	LastRemindedAt *time.Time           `json:"last_reminded_at,omitempty"`
	CanRemindAt    *time.Time           `json:"can_remind_at,omitempty"`
	Extension      *RosterExtensionDTO  `json:"extension,omitempty"`
}

// AssignmentRosterDTO: GET /assignments/:id/roster.
type AssignmentRosterDTO struct {
	Assignment TeacherAssignmentRef `json:"assignment"`
	Counts     map[string]int       `json:"counts"`
	Items      []RosterRowDTO       `json:"items"`
	Total      int                  `json:"total"`
	Page       int                  `json:"page"`
	PageSize   int                  `json:"page_size"`
}

// ScoreBucketDTO: số học viên có điểm (0..100) trong [From, To].
type ScoreBucketDTO struct {
	From  int `json:"from"`
	To    int `json:"to"`
	Count int `json:"count"`
}

// FailedTestDTO: một test bị trượt (số thứ tự theo display_order lúc chấm, 1-based).
type FailedTestDTO struct {
	Number      int     `json:"number"`
	Hidden      bool    `json:"hidden"`
	FailedCount int64   `json:"failed_count"`
	RunCount    int64   `json:"run_count"`
	FailRate    float64 `json:"fail_rate"`
}

// QualityWarningDTO: cảnh báo chất lượng đề (ưu tiên 3).
type QualityWarningDTO struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Value   float64 `json:"value"`
	Test    *int    `json:"test_number,omitempty"`
}

// NotSubmittedStudentDTO: học viên chưa nộp.
type NotSubmittedStudentDTO struct {
	StudentID      uuid.UUID  `json:"student_id"`
	StudentName    string     `json:"student_name"`
	UserName       string     `json:"user_name"`
	AvatarURL      *string    `json:"avatar_url,omitempty"`
	LastRemindedAt *time.Time `json:"last_reminded_at,omitempty"`
	CanRemindAt    *time.Time `json:"can_remind_at,omitempty"`
}

// AssignmentStatsDTO: GET /assignments/:id/stats.
type AssignmentStatsDTO struct {
	Assignment           AssignmentStatsRef       `json:"assignment"`
	StudentCount         int                      `json:"student_count"`
	SubmittedCount       int                      `json:"submitted_count"`
	SubmitRate           float64                  `json:"submit_rate"`
	GradedCount          int                      `json:"graded_count"`
	AcceptedCount        int                      `json:"accepted_count"`
	AcceptedRate         float64                  `json:"accepted_rate"`
	AverageScore         *float64                 `json:"average_score,omitempty"`
	CompileErrorCount    int                      `json:"compile_error_count"`
	LateCount            int                      `json:"late_count"`
	AwaitingFinalization int                      `json:"awaiting_finalization_count"`
	FinalizedCount       int                      `json:"finalized_count"`
	VerdictBreakdown     map[string]int           `json:"verdict_breakdown"`
	ScoreDistribution    []ScoreBucketDTO         `json:"score_distribution"`
	MostFailedTests      []FailedTestDTO          `json:"most_failed_tests"`
	NotSubmitted         []NotSubmittedStudentDTO `json:"not_submitted"`
	QualityWarnings      []QualityWarningDTO      `json:"quality_warnings"`
}

// RemindAssignmentDTO: POST /assignments/:id/reminders. student_ids rỗng = mọi học viên đang học chưa nộp.
type RemindAssignmentDTO struct {
	StudentIDs []string `json:"student_ids" validate:"omitempty,max=500,dive,uuid"`
	Message    string   `json:"message" validate:"omitempty,max=500"`
}

// ReminderSkipDTO: học viên không được nhắc lần này.
type ReminderSkipDTO struct {
	StudentID     uuid.UUID  `json:"student_id"`
	Reason        string     `json:"reason"`
	NextAllowedAt *time.Time `json:"next_allowed_at,omitempty"`
}

// RemindResultDTO: kết quả nhắc.
type RemindResultDTO struct {
	Reminded      []uuid.UUID       `json:"reminded"`
	Skipped       []ReminderSkipDTO `json:"skipped"`
	CooldownHours int               `json:"cooldown_hours"`
}

// ReminderHistoryDTO: một lần nhắc.
type ReminderHistoryDTO struct {
	ID          uuid.UUID `json:"id"`
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	SentBy      uuid.UUID `json:"sent_by"`
	SenderName  string    `json:"sent_by_name"`
	Message     *string   `json:"message,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// FinalizeAssignmentGradesDTO: POST /assignments/:id/finalize-grades.
type FinalizeAssignmentGradesDTO struct {
	// Mode: accepted (mặc định, chỉ bài đạt toàn bộ test/câu) | auto_graded (mọi bài đã chấm tự động có kết quả).
	Mode       string   `json:"mode" validate:"omitempty,oneof=accepted auto_graded"`
	StudentIDs []string `json:"student_ids" validate:"omitempty,max=500,dive,uuid"`
	// DryRun: true = chỉ xem trước (items: ai được chốt, điểm bao nhiêu), không ghi gì. Gọi lại với dry_run=false để xác nhận.
	DryRun bool `json:"dry_run"`
}

// AssignmentFinalizeItemDTO: một học viên sẽ được / đã được chốt điểm.
type AssignmentFinalizeItemDTO struct {
	StudentID    uuid.UUID  `json:"student_id"`
	StudentName  string     `json:"student_name"`
	SubmissionID uuid.UUID  `json:"submission_id"`
	AutoScore    int        `json:"auto_score"`
	Score        float64    `json:"score"`
	MaxScore     float64    `json:"max_score"`
	Action       string     `json:"action"`
	GradeID      *uuid.UUID `json:"grade_id,omitempty"`
}

// AssignmentFinalizeSkipDTO: học viên không được chốt.
type AssignmentFinalizeSkipDTO struct {
	StudentID uuid.UUID `json:"student_id"`
	Reason    string    `json:"reason"`
}

// AssignmentFinalizeResultDTO: kết quả chốt điểm hàng loạt.
type AssignmentFinalizeResultDTO struct {
	DryRun     bool                        `json:"dry_run"`
	Items      []AssignmentFinalizeItemDTO `json:"items"`
	Finalized  int                         `json:"finalized"`
	Created    int                         `json:"created"`
	KeptManual int                         `json:"kept_manual"`
	// ReplacedAutoZero: điểm 0 tự động được thay bằng điểm tự động của bài nộp (học viên nộp sau khi bị cho 0 điểm).
	ReplacedAutoZero int                         `json:"replaced_auto_zero"`
	Skipped          []AssignmentFinalizeSkipDTO `json:"skipped"`
}

// ExtendAssignmentDTO: POST /assignments/:id/extend.
type ExtendAssignmentDTO struct {
	EndTime string `json:"end_time" validate:"required"`
}

// DuplicateAssignmentDTO: POST /assignments/:id/duplicate.
type DuplicateAssignmentDTO struct {
	ClassID   string  `json:"class_id" validate:"required,uuid"`
	Title     *string `json:"title" validate:"omitempty,min=1,max=255"`
	StartTime *string `json:"start_time"`
	EndTime   *string `json:"end_time"`
}

// DuplicateAssignmentResultDTO: POST /assignments/:id/duplicate (201). Không trả test case (kể cả expected output test ẩn).
type DuplicateAssignmentResultDTO struct {
	Assignment          AssignmentResponseDTO `json:"assignment"`
	TestCaseCount       int                   `json:"test_case_count"`
	HiddenTestCaseCount int                   `json:"hidden_test_case_count"`
}

// RegradeResultDTO: POST /assignments/:id/regrade.
type RegradeResultDTO struct {
	Marked  int64 `json:"marked"`
	Started bool  `json:"started"`
	// FinalizedGrades: số điểm ĐÃ CHỐT của bài trong sổ điểm. Chấm lại KHÔNG sửa điểm đã chốt; giảng viên cần xem lại các
	// điểm này nếu kết quả chấm thay đổi.
	FinalizedGrades int64 `json:"finalized_grades"`
}

// CreateExtensionRequestDTO: POST /assignments/:id/extension-requests (học viên).
type CreateExtensionRequestDTO struct {
	Reason         string `json:"reason" validate:"required,min=1,max=1000"`
	RequestedUntil string `json:"requested_until" validate:"required"`
}

// DecideExtensionRequestDTO: POST /extension-requests/:requestId/approve|reject.
type DecideExtensionRequestDTO struct {
	ApprovedUntil *string `json:"approved_until"`
	Note          *string `json:"note" validate:"omitempty,max=1000"`
}

// ExtensionRequestDTO: một yêu cầu gia hạn.
type ExtensionRequestDTO struct {
	ID             uuid.UUID  `json:"id"`
	AssignmentID   uuid.UUID  `json:"assignment_id"`
	StudentID      uuid.UUID  `json:"student_id"`
	StudentName    string     `json:"student_name,omitempty"`
	Reason         string     `json:"reason"`
	RequestedDays  int        `json:"requested_days"`
	RequestedUntil *time.Time `json:"requested_until,omitempty"`
	Status         string     `json:"status"`
	ReviewedBy     *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedAt     *time.Time `json:"reviewed_at,omitempty"`
	ReviewNote     *string    `json:"review_note,omitempty"`
	ApprovedUntil  *time.Time `json:"approved_until,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

// ZeroGradesDTO: POST|DELETE /assignments/:id/zero-grades. student_ids rỗng = mọi học viên đang học chưa nộp.
type ZeroGradesDTO struct {
	StudentIDs []string `json:"student_ids" validate:"omitempty,max=500,dive,uuid"`
}

// ZeroGradesUndoDTO: POST /assignments/:id/zero-grades/undo — student_ids bắt buộc, không rỗng.
type ZeroGradesUndoDTO struct {
	StudentIDs []string `json:"student_ids" validate:"required,min=1,max=500,dive,uuid"`
}

// ZeroGradesResultDTO: kết quả cho 0 điểm / gỡ 0 điểm.
type ZeroGradesResultDTO struct {
	Affected []uuid.UUID                 `json:"affected"`
	Skipped  []AssignmentFinalizeSkipDTO `json:"skipped"`
}
