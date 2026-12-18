package repository

// assignment_manage_repository.go: truy vấn cho trang "Việc cần làm" và quản lý bài tập của giảng viên.
//
// Một định nghĩa duy nhất cho mọi số liệu:
//   - "Bài giảng viên quản lý": đúng định nghĩa chủ bài của CanManage (assignmentOwnerJoinsAndCheck: host phiên live, giảng
//     viên lớp trong teacher_classes, giảng viên chủ khoá).
//   - "Lớp của bài": class_id của bài, hoặc lớp của phiên live mà bài gắn vào.
//   - "Học viên của bài": học viên ĐANG học lớp đó (StudentClassActiveCondition). Bài nộp của người đã rời lớp không tính.
//   - Mỗi học viên chỉ tính bài nộp MỚI NHẤT (created_at, id làm tie-breaker).
//   - "Chờ chốt": bài nộp mới nhất được chấm tự động (ngôn ngữ máy chấm chạy được, hoặc trắc nghiệm "json") đã có kết quả
//     (không pending / system_error) và học viên chưa có điểm ĐÃ CHỐT (grades.is_final) của bài ở sổ điểm lớp.
//   - "Cần chấm tay": bài nộp mới nhất không chấm tự động được (tự luận "text", ngôn ngữ máy chấm không chạy) và chưa có
//     điểm đã chốt.
//   - "Kẹt chấm": bài code mới nhất đang system_error (máy chấm lỗi) hoặc pending lâu hơn ngưỡng (stuckBefore).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// Bài trắc nghiệm / tự luận tạo ở phòng live và ở trang Bài tập lưu loại bài trong starter_code dạng JSON
// {"type":"multiple_choice"|"essay", ...} và để `language` rỗng. Cột kind đọc cả hai nguồn (language "json"/"text" của bài
// cũ, và JSON này); service dùng cùng hai mẫu để nhận ra loại bài của một bản ghi đã tải.
const (
	StarterTypeMultipleChoicePattern = `^\s*\{\s*"type"\s*:\s*"multiple_choice"`
	StarterTypeEssayPattern          = `^\s*\{\s*"type"\s*:\s*"essay"`
)

// ErrExtensionRequestExists: học viên đã có một yêu cầu gia hạn đang chờ cho bài này.
var ErrExtensionRequestExists = errors.New("extension request already pending")

// scActive: StudentClassActiveCondition trên bảng student_classes đặt alias sc (cùng SSOT, chỉ thêm tiền tố).
var scActive = strings.ReplaceAll(StudentClassActiveCondition, "status", "sc.status")

type AssignmentManageRepository struct {
	db *gorm.DB
}

func NewAssignmentManageRepository(db *gorm.DB) *AssignmentManageRepository {
	return &AssignmentManageRepository{db: db}
}

// ManagedAssignmentFilter: bộ lọc danh sách bài giảng viên quản lý. Trường rỗng = không lọc.
type ManagedAssignmentFilter struct {
	ClassID         *uuid.UUID
	AssignmentIDs   []uuid.UUID
	Statuses        []string // draft, scheduled, open, past_due, closed
	Types           []string // assignments.type: live_coding, homework, project
	Kinds           []string // code, multiple_choice, essay
	DueFrom, DueTo  *time.Time
	Search          string
	ExcludeArchived bool
	AwaitingOnly    bool // status gồm awaiting_finalization: bài có học viên chờ chốt / cần chấm tay (HỢP với Statuses)
	// OrgID: phạm vi tổ chức (scope=org): mọi bài của lớp thuộc tổ chức này thay cho "bài userID quản lý".
	OrgID *uuid.UUID
	// OrgCanWrite: phạm vi tổ chức — người gọi có ORG_ASSIGNMENTS_MANAGE ở OrgID (service tính qua org_access.go).
	OrgCanWrite bool
	// TodoSince: chỉ xét bài còn có thể sinh việc — hạn sau mốc này, chưa có hạn, chưa công bố, còn bài nộp chưa chốt điểm
	// hoặc còn yêu cầu gia hạn chờ duyệt (giới hạn quét cho trang việc cần làm / badge).
	TodoSince      *time.Time
	Sort           string
	Page, PageSize int // PageSize 0 = không phân trang
}

// ManagedAssignmentRow: một bài kèm số liệu nộp/chấm của lớp (một truy vấn gộp cho mọi bài).
type ManagedAssignmentRow struct {
	ID                 uuid.UUID
	Title              string
	Type               string
	Kind               string
	Status             string
	ClassID            *uuid.UUID
	ClassName          *string
	ClassStatus        *string
	SessionID          *uuid.UUID
	IsPublished        bool
	StartTime          *time.Time
	EndTime            *time.Time
	ClosedAt           *time.Time
	GracePeriodMinutes int
	// AllowLateSubmission / MaxLateDays: luật nộp muộn của bài (max_late_days = 0: không giới hạn ngày).
	AllowLateSubmission bool
	MaxLateDays         int
	// CanWrite: người gọi có quyền GHI trên bài (authorizeWrite).
	CanWrite     bool
	CreatedAt    time.Time
	StudentCount int64
	// UnresolvedMissingCount: học viên chưa nộp, chưa có điểm của bài và không có gia hạn riêng còn hiệu lực.
	UnresolvedMissingCount int64
	SubmittedCount         int64
	AwaitingCount          int64
	ManualCount            int64
	FinalizedCount         int64
	StuckPendingCount      int64
	JudgeErrorCount        int64
	PendingExtensionCount  int64
	Total                  int64 `gorm:"column:total_rows"`
}

// managedAssignmentsSQL: CTE "managed" (bài userID quản lý) + "latest" (bài nộp mới nhất của học viên đang học) + bảng gộp.
// extra: điều kiện thêm trên bảng assignments a / classes c (đã có tiền tố AND).
func managedAssignmentsSQL(extra string, org bool) string {
	owner := scopeJoins("a.deleted_at IS NULL"+extra, org)
	// can_write: người gọi qua được AssignmentManageService.authorizeWrite. Phạm vi cá nhân chỉ gồm bài người gọi quản lý
	// (CanManage) nên luôn đúng; phạm vi tổ chức: người gọi có ORG_ASSIGNMENTS_MANAGE ở tổ chức (@org_can_write, tính ở
	// service qua org_access.go) HOẶC tự là chủ bài (cùng luật assignmentOwnerJoinsAndCheck).
	canWrite := "TRUE"
	if org {
		canWrite = orgScopeCanWrite
	}
	return `
WITH managed AS (
  SELECT a.id, a.title, a.type, a.session_id, c.id AS class_id, c.name AS class_name, c.status AS class_status,
         a.is_published, a.start_time, a.end_time, a.closed_at, a.grace_period_minutes, a.created_at,
         COALESCE(a.allow_late_submission, false) AS allow_late_submission, COALESCE(a.max_late_days, 0) AS max_late_days,
         ` + canWrite + ` AS can_write,
         CASE WHEN EXISTS (SELECT 1 FROM unnest(a.language) l WHERE lower(trim(l)) = 'json')
                   OR a.starter_code ~* '` + StarterTypeMultipleChoicePattern + `' THEN 'multiple_choice'
              WHEN EXISTS (SELECT 1 FROM unnest(a.language) l WHERE lower(trim(l)) = 'text')
                   OR a.starter_code ~* '` + StarterTypeEssayPattern + `' THEN 'essay'
              ELSE 'code' END AS kind
  FROM assignments a` + owner + `
),
members AS (
  SELECT m.id AS assignment_id, count(sc.student_id) AS student_count,
         -- Chưa nộp, chưa có điểm của bài (vd chưa "cho 0 điểm") và không có gia hạn riêng còn hiệu lực: việc còn phải xử lý.
         count(sc.student_id) FILTER (WHERE
           NOT EXISTS (SELECT 1 FROM submissions s WHERE s.assignment_id = m.id AND s.user_id = sc.student_id AND s.deleted_at IS NULL)
           AND NOT EXISTS (SELECT 1 FROM grades g WHERE g.assignment_id = m.id AND g.student_id = sc.student_id
                           AND g.class_id = m.class_id AND g.deleted_at IS NULL)
           AND NOT EXISTS (SELECT 1 FROM extension_requests er WHERE er.assignment_id = m.id AND er.student_id = sc.student_id
                           AND er.status = 'approved' AND er.deleted_at IS NULL
                           AND er.approved_until + make_interval(mins => GREATEST(m.grace_period_minutes, 0)::int) > @now)
         ) AS unresolved_missing_count
  FROM managed m
  LEFT JOIN (student_classes sc JOIN users su ON su.id = sc.student_id AND su.deleted_at IS NULL)
         ON sc.class_id = m.class_id AND ` + scActive + `
  GROUP BY m.id
),
latest AS (
  SELECT DISTINCT ON (s.assignment_id, s.user_id)
         s.assignment_id, s.user_id, m.class_id, lower(trim(s.language)) AS lang, s.verdict, s.created_at
  FROM submissions s
  JOIN managed m ON m.id = s.assignment_id
  JOIN student_classes sc ON sc.class_id = m.class_id AND sc.student_id = s.user_id AND ` + scActive + `
  JOIN users su ON su.id = s.user_id AND su.deleted_at IS NULL
  WHERE s.deleted_at IS NULL
  ORDER BY s.assignment_id, s.user_id, s.created_at DESC, s.id DESC
),
flags AS (
  SELECT l.assignment_id,
         EXISTS (SELECT 1 FROM grades g WHERE g.assignment_id = l.assignment_id AND g.student_id = l.user_id
                 AND g.class_id = l.class_id AND g.is_final AND g.deleted_at IS NULL) AS is_final_grade,
         (l.lang IN @judge OR l.lang = 'json') AS is_auto,
         -- Điểm do giảng viên nhập (chưa chốt, không phải điểm 0 tự động): bài chấm tay có điểm thì chờ chốt, không còn "cần chấm tay".
         EXISTS (SELECT 1 FROM grades g WHERE g.assignment_id = l.assignment_id AND g.student_id = l.user_id
                 AND g.class_id = l.class_id AND g.auto_zero_at IS NULL AND g.deleted_at IS NULL) AS has_manual_grade,
         (l.lang IN @judge) AS is_code,
         l.verdict, l.created_at
  FROM latest l
),
agg AS (
  SELECT assignment_id,
         count(*) AS submitted_count,
         count(*) FILTER (WHERE is_final_grade) AS finalized_count,
         count(*) FILTER (WHERE NOT is_final_grade AND ((is_auto AND verdict NOT IN ('pending', 'system_error'))
                                                        OR (NOT is_auto AND has_manual_grade))) AS awaiting_count,
         count(*) FILTER (WHERE NOT is_final_grade AND NOT is_auto AND NOT has_manual_grade) AS manual_count,
         count(*) FILTER (WHERE NOT is_final_grade AND is_code AND verdict = 'pending' AND created_at < @stuck_before) AS stuck_pending_count,
         count(*) FILTER (WHERE NOT is_final_grade AND is_code AND verdict = 'system_error') AS judge_error_count
  FROM flags GROUP BY assignment_id
),
ext AS (
  SELECT er.assignment_id, count(*) AS pending_extension_count
  FROM extension_requests er JOIN managed m ON m.id = er.assignment_id
  WHERE er.status = 'pending' AND er.deleted_at IS NULL
  GROUP BY er.assignment_id
),
result AS (
  SELECT m.id, m.title, m.type, m.kind, m.session_id, m.class_id, m.class_name, m.class_status, m.is_published,
         m.start_time, m.end_time, m.closed_at, m.grace_period_minutes, m.allow_late_submission, m.max_late_days, m.can_write, m.created_at,
         CASE WHEN NOT m.is_published THEN 'draft'
              WHEN m.start_time IS NOT NULL AND m.start_time > @now THEN 'scheduled'
              WHEN m.closed_at IS NOT NULL AND m.closed_at <= @now THEN 'closed'
              WHEN m.end_time IS NOT NULL
                   AND m.end_time + make_interval(mins => GREATEST(m.grace_period_minutes, 0)::int) < @now THEN 'past_due'
              ELSE 'open' END AS status,
         COALESCE(mem.student_count, 0) AS student_count,
         COALESCE(mem.unresolved_missing_count, 0) AS unresolved_missing_count,
         COALESCE(agg.submitted_count, 0) AS submitted_count,
         COALESCE(agg.finalized_count, 0) AS finalized_count,
         COALESCE(agg.awaiting_count, 0) AS awaiting_count,
         COALESCE(agg.manual_count, 0) AS manual_count,
         COALESCE(agg.stuck_pending_count, 0) AS stuck_pending_count,
         COALESCE(agg.judge_error_count, 0) AS judge_error_count,
         COALESCE(ext.pending_extension_count, 0) AS pending_extension_count
  FROM managed m
  LEFT JOIN members mem ON mem.assignment_id = m.id
  LEFT JOIN agg ON agg.assignment_id = m.id
  LEFT JOIN ext ON ext.assignment_id = m.id
)`
}

var managedAssignmentSorts = map[string]string{
	"due_asc":       "end_time ASC NULLS LAST, created_at DESC, id",
	"due_desc":      "end_time DESC NULLS LAST, created_at DESC, id",
	"created_desc":  "created_at DESC, id",
	"created_asc":   "created_at ASC, id",
	"title_asc":     "lower(title) ASC, id",
	"awaiting_desc": "awaiting_count DESC, end_time ASC NULLS LAST, id",
}

// ValidManagedAssignmentSort: sort có được hỗ trợ không ("" = mặc định due_asc).
func ValidManagedAssignmentSort(sort string) bool {
	_, ok := managedAssignmentSorts[sort]
	return ok || sort == ""
}

// ListManagedAssignments: bài userID quản lý theo bộ lọc, kèm số liệu, và tổng số dòng (trước phân trang).
func (r *AssignmentManageRepository) ListManagedAssignments(ctx context.Context, userID uuid.UUID, now, stuckBefore time.Time,
	judgeable []string, f ManagedAssignmentFilter) ([]ManagedAssignmentRow, int64, error) {
	params := map[string]interface{}{"uid": userID, "now": now, "stuck_before": stuckBefore, "judge": judgeable}
	extra := ""
	if f.ClassID != nil {
		extra += " AND c.id = @class_id"
		params["class_id"] = *f.ClassID
	}
	if len(f.AssignmentIDs) > 0 {
		extra += " AND a.id IN @ids"
		params["ids"] = f.AssignmentIDs
	}
	if f.ExcludeArchived {
		extra += " AND (c.id IS NULL OR c.status <> 'archived')"
	}
	if f.OrgID != nil {
		params["org"] = *f.OrgID
		params["org_can_write"] = f.OrgCanWrite
	}
	if f.TodoSince != nil {
		extra += ` AND (a.end_time IS NULL OR a.end_time > @todo_since OR NOT a.is_published
       OR EXISTS (SELECT 1 FROM submissions ts WHERE ts.assignment_id = a.id AND ts.deleted_at IS NULL
                  AND NOT EXISTS (SELECT 1 FROM grades tg WHERE tg.assignment_id = a.id AND tg.student_id = ts.user_id
                                  AND tg.is_final AND tg.deleted_at IS NULL))
       OR EXISTS (SELECT 1 FROM extension_requests te WHERE te.assignment_id = a.id AND te.status = 'pending' AND te.deleted_at IS NULL))`
		params["todo_since"] = *f.TodoSince
	}
	if len(f.Types) > 0 {
		extra += " AND a.type IN @types"
		params["types"] = f.Types
	}
	if f.DueFrom != nil {
		extra += " AND a.end_time >= @due_from"
		params["due_from"] = *f.DueFrom
	}
	if f.DueTo != nil {
		extra += " AND a.end_time <= @due_to"
		params["due_to"] = *f.DueTo
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		extra += ` AND a.title ILIKE @search`
		params["search"] = "%" + escapeManageLike(s) + "%"
	}
	where := []string{"TRUE"}
	// status (csv) là phép HỢP: bài khớp BẤT KỲ trạng thái nào được chọn (awaiting_finalization cũng vậy).
	var statusOr []string
	if len(f.Statuses) > 0 {
		statusOr = append(statusOr, "status IN @statuses")
		params["statuses"] = f.Statuses
	}
	if f.AwaitingOnly {
		statusOr = append(statusOr, "awaiting_count > 0 OR manual_count > 0")
	}
	if len(statusOr) > 0 {
		where = append(where, "("+strings.Join(statusOr, " OR ")+")")
	}
	if len(f.Kinds) > 0 {
		where = append(where, "kind IN @kinds")
		params["kinds"] = f.Kinds
	}
	order := managedAssignmentSorts[f.Sort]
	if order == "" {
		order = managedAssignmentSorts["due_asc"]
	}
	q := managedAssignmentsSQL(extra, f.OrgID != nil) + `
SELECT result.*, count(*) OVER () AS total_rows FROM result WHERE ` + strings.Join(where, " AND ") + ` ORDER BY ` + order
	if f.PageSize > 0 {
		page := f.Page
		if page < 1 {
			page = 1
		}
		q += fmt.Sprintf(" LIMIT %d OFFSET %d", f.PageSize, (page-1)*f.PageSize)
	}
	var rows []ManagedAssignmentRow
	if err := r.db.WithContext(ctx).Raw(q, params).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	var total int64
	if len(rows) > 0 {
		total = rows[0].Total
	} else if f.PageSize > 0 && f.Page > 1 {
		// Trang vượt quá cuối: vẫn trả đúng tổng.
		cnt := managedAssignmentsSQL(extra, f.OrgID != nil) + ` SELECT count(*) FROM result WHERE ` + strings.Join(where, " AND ")
		if err := r.db.WithContext(ctx).Raw(cnt, params).Scan(&total).Error; err != nil {
			return nil, 0, err
		}
	}
	return rows, total, nil
}

// orgScopeJoins: như assignmentOwnerJoinsAndCheck nhưng phạm vi là mọi bài của lớp thuộc tổ chức @org (scope=org).
const orgScopeJoins = `
    LEFT JOIN livestream_sessions ls ON ls.id = a.session_id AND ls.deleted_at IS NULL
    JOIN classes c ON c.id = COALESCE(a.class_id, ls.class_id) AND c.deleted_at IS NULL
   WHERE %s AND c.organization_id = @org`

// scopeJoins: phần FROM ... WHERE của "bài trong phạm vi": bài người gọi quản lý (@uid), hoặc bài của tổ chức (@org).
func scopeJoins(where string, org bool) string {
	if org {
		return fmt.Sprintf(orgScopeJoins, where)
	}
	return fmt.Sprintf(assignmentOwnerJoinsAndCheck, where)
}

// orgScopeCanWrite: can_write của một dòng trong phạm vi tổ chức (bảng a, ls, c của orgScopeJoins).
const orgScopeCanWrite = `(@org_can_write
  OR ls.host_id = @uid
  OR EXISTS (SELECT 1 FROM courses co WHERE co.id = COALESCE(c.course_id, ls.course_id) AND co.deleted_at IS NULL AND co.instructor_id = @uid)
  OR EXISTS (SELECT 1 FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.teacher_id = @uid))`

// ClassOrganizationID: tổ chức của lớp (nil = lớp cá nhân); found=false khi lớp không tồn tại.
func (r *AssignmentManageRepository) ClassOrganizationID(ctx context.Context, classID uuid.UUID) (orgID *uuid.UUID, found bool, err error) {
	var rows []struct{ OrganizationID *uuid.UUID }
	if err := r.db.WithContext(ctx).Raw(`SELECT organization_id FROM classes WHERE id = ? AND deleted_at IS NULL`, classID).Scan(&rows).Error; err != nil {
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, false, nil
	}
	return rows[0].OrganizationID, true, nil
}

// escapeLike: escape ký tự đại diện của LIKE để từ khoá khớp nguyên văn.
func escapeManageLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// PendingExtensionRow: một yêu cầu gia hạn đang chờ của bài userID quản lý.
type PendingExtensionRow struct {
	ID             uuid.UUID
	AssignmentID   uuid.UUID
	Title          string
	ClassID        *uuid.UUID
	ClassName      *string
	StudentID      uuid.UUID
	FullName       *string
	UserName       string
	Reason         string
	RequestedDays  int
	RequestedUntil *time.Time
	CreatedAt      time.Time
	Total          int64 `gorm:"column:total_rows"`
}

// ListPendingExtensions: yêu cầu gia hạn đang chờ của các bài userID quản lý (cũ nhất trước), tối đa limit dòng + tổng số.
func (r *AssignmentManageRepository) ListPendingExtensions(ctx context.Context, userID uuid.UUID, classID, orgID *uuid.UUID, limit int) ([]PendingExtensionRow, int64, error) {
	extra := " AND (c.id IS NULL OR c.status <> 'archived')"
	params := map[string]interface{}{"uid": userID, "limit": limit}
	if classID != nil {
		extra += " AND c.id = @class_id"
		params["class_id"] = *classID
	}
	if orgID != nil {
		params["org"] = *orgID
	}
	owner := scopeJoins("a.deleted_at IS NULL"+extra, orgID != nil)
	q := `
WITH managed AS (SELECT a.id, a.title, c.id AS class_id, c.name AS class_name FROM assignments a` + owner + `)
SELECT er.id, er.assignment_id, m.title, m.class_id, m.class_name, er.student_id, u.full_name, u.user_name, er.reason,
       er.requested_days, er.requested_until, er.created_at, count(*) OVER () AS total_rows
FROM extension_requests er
JOIN managed m ON m.id = er.assignment_id
JOIN users u ON u.id = er.student_id AND u.deleted_at IS NULL
WHERE er.status = 'pending' AND er.deleted_at IS NULL
ORDER BY er.created_at ASC, er.id
LIMIT @limit`
	var rows []PendingExtensionRow
	if err := r.db.WithContext(ctx).Raw(q, params).Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	var total int64
	if len(rows) > 0 {
		total = rows[0].Total
	}
	return rows, total, nil
}

// AssignmentClassID: lớp của bài (class_id, hoặc lớp của phiên live). nil khi bài không gắn lớp nào / không tồn tại.
func (r *AssignmentManageRepository) AssignmentClassID(ctx context.Context, assignmentID uuid.UUID) (*uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`
SELECT COALESCE(a.class_id, ls.class_id) FROM assignments a
LEFT JOIN livestream_sessions ls ON ls.id = a.session_id AND ls.deleted_at IS NULL
WHERE a.id = ? AND a.deleted_at IS NULL AND COALESCE(a.class_id, ls.class_id) IS NOT NULL`, assignmentID).Scan(&ids).Error
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return &ids[0], nil
}

// RosterRow: một học viên đang học lớp của bài, kèm bài nộp mới nhất, điểm của bài, lần nhắc gần nhất, gia hạn gần nhất.
type RosterRow struct {
	StudentID          uuid.UUID
	FullName           *string
	UserName           string
	AvatarURL          *string
	SubmissionID       *uuid.UUID
	Language           *string
	Verdict            *string
	Score              *int
	TestCasesPassed    *int
	TotalTestCases     *int
	IsLate             *bool
	SubmittedAt        *time.Time
	RegradeRequestedAt *time.Time
	Attempts           int
	GradeID            *uuid.UUID
	GradeScore         *float64
	GradeMaxScore      *float64
	GradeIsFinal       *bool
	// GradeAutoZero: điểm của bài là điểm 0 do "Cho 0 điểm" tạo (grades.auto_zero_at), chưa bị giảng viên sửa.
	GradeAutoZero   *bool
	LastRemindedAt  *time.Time
	ExtensionID     *uuid.UUID
	ExtensionStatus *string
	ApprovedUntil   *time.Time
	RequestedUntil  *time.Time
	// ActiveUntil: approved_until muộn nhất của các yêu cầu đã duyệt (yêu cầu mới nhất có thể đang chờ / bị từ chối).
	ActiveUntil *time.Time
}

// Roster: mọi học viên đang học lớp classID với số liệu của bài assignmentID (một truy vấn), xếp theo tên.
func (r *AssignmentManageRepository) Roster(ctx context.Context, assignmentID, classID uuid.UUID) ([]RosterRow, error) {
	var rows []RosterRow
	err := r.db.WithContext(ctx).Raw(`
WITH members AS (
  SELECT sc.student_id FROM student_classes sc WHERE sc.class_id = @cid AND `+scActive+`
),
latest AS (
  SELECT DISTINCT ON (s.user_id) s.user_id, s.id, s.language, s.verdict, s.score, s.test_cases_passed, s.total_test_cases,
         s.is_late, s.created_at, s.regrade_requested_at
  FROM submissions s
  WHERE s.assignment_id = @aid AND s.deleted_at IS NULL AND s.user_id IN (SELECT student_id FROM members)
  ORDER BY s.user_id, s.created_at DESC, s.id DESC
),
attempts AS (
  SELECT user_id, count(*) AS n FROM submissions WHERE assignment_id = @aid AND deleted_at IS NULL GROUP BY user_id
),
grade AS (
  SELECT DISTINCT ON (g.student_id) g.student_id, g.id, g.score, g.max_score, g.is_final, (g.auto_zero_at IS NOT NULL) AS auto_zero
  FROM grades g WHERE g.assignment_id = @aid AND g.class_id = @cid AND g.deleted_at IS NULL
  ORDER BY g.student_id, g.is_final DESC, g.graded_at DESC, g.created_at DESC
),
rem AS (
  SELECT student_id, max(created_at) AS last FROM assignment_reminders WHERE assignment_id = @aid GROUP BY student_id
),
ext AS (
  SELECT DISTINCT ON (student_id) student_id, id, status, approved_until, requested_until
  FROM extension_requests WHERE assignment_id = @aid AND deleted_at IS NULL
  ORDER BY student_id, created_at DESC, id DESC
),
ext_until AS (
  -- Hạn riêng hiệu lực = approved_until muộn nhất trong các yêu cầu ĐÃ DUYỆT (cùng luật với đường nộp bài).
  SELECT student_id, max(approved_until) AS active_until
  FROM extension_requests WHERE assignment_id = @aid AND deleted_at IS NULL AND status = 'approved'
  GROUP BY student_id
)
SELECT u.id AS student_id, u.full_name, u.user_name, u.avatar_url,
       l.id AS submission_id, l.language, l.verdict, l.score, l.test_cases_passed, l.total_test_cases, l.is_late,
       l.created_at AS submitted_at, l.regrade_requested_at, COALESCE(att.n, 0) AS attempts,
       g.id AS grade_id, g.score AS grade_score, g.max_score AS grade_max_score, g.is_final AS grade_is_final,
       g.auto_zero AS grade_auto_zero,
       rem.last AS last_reminded_at,
       ext.id AS extension_id, ext.status AS extension_status, ext.approved_until, ext.requested_until,
       eu.active_until
FROM members mb
JOIN users u ON u.id = mb.student_id AND u.deleted_at IS NULL
LEFT JOIN latest l ON l.user_id = mb.student_id
LEFT JOIN attempts att ON att.user_id = mb.student_id
LEFT JOIN grade g ON g.student_id = mb.student_id
LEFT JOIN rem ON rem.student_id = mb.student_id
LEFT JOIN ext ON ext.student_id = mb.student_id
LEFT JOIN ext_until eu ON eu.student_id = mb.student_id
ORDER BY COALESCE(NULLIF(u.full_name, ''), u.user_name) ASC, u.id ASC`,
		map[string]interface{}{"aid": assignmentID, "cid": classID}).Scan(&rows).Error
	return rows, err
}

// FailedTestRow: số học viên (bài code mới nhất) trượt từng test.
type FailedTestRow struct {
	Number      int
	Hidden      bool
	FailedCount int64
	RunCount    int64
}

// FailedTests: test bị trượt nhiều nhất trên bài code MỚI NHẤT của học viên đang học (tests[] của máy chấm), tối đa limit.
func (r *AssignmentManageRepository) FailedTests(ctx context.Context, assignmentID, classID uuid.UUID, judgeable []string, limit int) ([]FailedTestRow, error) {
	var rows []FailedTestRow
	err := r.db.WithContext(ctx).Raw(`
WITH latest AS (
  SELECT DISTINCT ON (s.user_id) s.test_results, s.language, s.verdict
  FROM submissions s
  JOIN student_classes sc ON sc.class_id = @cid AND sc.student_id = s.user_id AND `+scActive+`
  WHERE s.assignment_id = @aid AND s.deleted_at IS NULL
  ORDER BY s.user_id, s.created_at DESC, s.id DESC
)
SELECT (t->>'number')::int AS number, bool_or(COALESCE((t->>'hidden')::boolean, false)) AS hidden,
       count(*) FILTER (WHERE t->>'status' <> 'accepted') AS failed_count, count(*) AS run_count
FROM latest l, jsonb_array_elements(l.test_results) t
WHERE l.test_results IS NOT NULL AND jsonb_typeof(l.test_results) = 'array' AND lower(trim(l.language)) IN @judge
  AND l.verdict NOT IN ('pending', 'system_error') AND (t->>'number') ~ '^[0-9]+$'
GROUP BY 1
HAVING count(*) FILTER (WHERE t->>'status' <> 'accepted') > 0
ORDER BY failed_count DESC, number ASC
LIMIT @limit`, map[string]interface{}{"aid": assignmentID, "cid": classID, "judge": judgeable, "limit": limit}).Scan(&rows).Error
	return rows, err
}

// ============================================================================
// Nhắc nộp bài
// ============================================================================

// RecordReminders ghi lịch sử nhắc cho các học viên ngoài thời gian chờ (cooldown) và trả người được ghi; người còn trong
// thời gian chờ trả kèm mốc được nhắc lại. Khoá advisory theo bài: hai lần nhắc song song không cùng lọt.
func (r *AssignmentManageRepository) RecordReminders(ctx context.Context, assignmentID, sentBy uuid.UUID, students []uuid.UUID,
	message *string, now time.Time, cooldown time.Duration) (sent []uuid.UUID, cooling map[uuid.UUID]time.Time, err error) {
	cooling = map[uuid.UUID]time.Time{}
	if len(students) == 0 {
		return nil, cooling, nil
	}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "assignment_reminder:"+assignmentID.String()).Error; err != nil {
			return err
		}
		var recent []struct {
			StudentID uuid.UUID
			Last      time.Time
		}
		if err := tx.Raw(`SELECT student_id, max(created_at) AS last FROM assignment_reminders
			WHERE assignment_id = ? AND student_id IN ? AND created_at > ? GROUP BY student_id`,
			assignmentID, students, now.Add(-cooldown)).Scan(&recent).Error; err != nil {
			return err
		}
		for _, rc := range recent {
			cooling[rc.StudentID] = rc.Last.Add(cooldown)
		}
		rows := make([]model.AssignmentReminder, 0, len(students))
		for _, id := range students {
			if _, wait := cooling[id]; wait {
				continue
			}
			rows = append(rows, model.AssignmentReminder{AssignmentID: assignmentID, StudentID: id, SentBy: sentBy, Message: message, CreatedAt: now})
			sent = append(sent, id)
		}
		if len(rows) == 0 {
			return nil
		}
		return tx.Create(&rows).Error
	})
	if err != nil {
		return nil, nil, err
	}
	return sent, cooling, nil
}

// ReminderRow: một lần nhắc kèm tên học viên và người nhắc.
type ReminderRow struct {
	ID              uuid.UUID
	StudentID       uuid.UUID
	StudentFullName *string
	StudentUserName string
	SentBy          uuid.UUID
	SenderFullName  *string
	SenderUserName  *string
	Message         *string
	CreatedAt       time.Time
}

// ListReminders: lịch sử nhắc của bài, mới nhất trước, tối đa limit.
func (r *AssignmentManageRepository) ListReminders(ctx context.Context, assignmentID uuid.UUID, limit int) ([]ReminderRow, error) {
	var rows []ReminderRow
	err := r.db.WithContext(ctx).Raw(`
SELECT ar.id, ar.student_id, su.full_name AS student_full_name, su.user_name AS student_user_name, ar.sent_by,
       tu.full_name AS sender_full_name, tu.user_name AS sender_user_name, ar.message, ar.created_at
FROM assignment_reminders ar
JOIN users su ON su.id = ar.student_id
LEFT JOIN users tu ON tu.id = ar.sent_by
WHERE ar.assignment_id = ?
ORDER BY ar.created_at DESC, ar.id DESC
LIMIT ?`, assignmentID, limit).Scan(&rows).Error
	return rows, err
}

// ============================================================================
// Hạn nộp: gia hạn cả lớp, đóng sớm, mở lại
// ============================================================================

// ExtendDeadline đặt hạn nộp mới cho bài và bỏ trạng thái đóng sớm.
func (r *AssignmentManageRepository) ExtendDeadline(ctx context.Context, assignmentID uuid.UUID, endTime time.Time) error {
	return r.db.WithContext(ctx).Model(&model.Assignment{}).Where("id = ?", assignmentID).
		Updates(map[string]interface{}{"end_time": endTime, "closed_at": nil, "updated_at": time.Now()}).Error
}

// SetClosed đóng (closedAt khác nil, chỉ khi đang mở) hoặc mở lại (nil, chỉ khi đang đóng). changed=false: trạng thái đã
// như yêu cầu (hoặc bài không tồn tại).
func (r *AssignmentManageRepository) SetClosed(ctx context.Context, assignmentID uuid.UUID, closedAt *time.Time) (bool, error) {
	q := r.db.WithContext(ctx).Model(&model.Assignment{}).Where("id = ?", assignmentID)
	if closedAt != nil {
		q = q.Where("closed_at IS NULL")
	} else {
		q = q.Where("closed_at IS NOT NULL")
	}
	res := q.Updates(map[string]interface{}{"closed_at": closedAt, "updated_at": time.Now()})
	return res.RowsAffected > 0, res.Error
}

// DuplicateAssignment ghi bản sao (đã dựng sẵn, chưa có id) và bộ test case của nó trong MỘT transaction. Select("*") để
// giá trị 0/false (ân hạn 0 phút, không hiện recap...) không bị thay bằng default của cột.
func (r *AssignmentManageRepository) DuplicateAssignment(ctx context.Context, copyA *model.Assignment, tests []model.TestCase) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		copyA.TestCases, copyA.Submissions, copyA.ExtensionRequests = nil, nil, nil
		copyA.Session, copyA.Class = nil, nil
		if err := tx.Select("*").Omit("Session", "Class", "TestCases", "Submissions", "ExtensionRequests").Create(copyA).Error; err != nil {
			return err
		}
		if len(tests) == 0 {
			return nil
		}
		for i := range tests {
			tests[i].ID = uuid.Nil
			tests[i].AssignmentID = copyA.ID
			tests[i].Assignment = nil
			tests[i].DeletedAt = gorm.DeletedAt{}
		}
		return tx.Select("*").Omit("Assignment").Create(&tests).Error
	})
}

// ActiveMemberIDs: học viên đang học lớp, trong danh sách ids (ids rỗng = mọi học viên).
func (r *AssignmentManageRepository) ActiveMemberIDs(ctx context.Context, classID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	q := r.db.WithContext(ctx).Table("student_classes sc").Select("sc.student_id").
		Joins("JOIN users u ON u.id = sc.student_id AND u.deleted_at IS NULL").
		Where("sc.class_id = ? AND "+scActive, classID)
	if len(ids) > 0 {
		q = q.Where("sc.student_id IN ?", ids)
	}
	var out []uuid.UUID
	err := q.Scan(&out).Error
	return out, err
}

// ClassTeacherIDs: giảng viên được phân công vào lớp (teacher_classes) — người nhận thông báo yêu cầu gia hạn mới.
func (r *AssignmentManageRepository) ClassTeacherIDs(ctx context.Context, classID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Model(&model.TeacherClass{}).Where("class_id = ?", classID).Distinct().Pluck("teacher_id", &ids).Error
	return ids, err
}

// ============================================================================
// Gia hạn từng học viên (extension_requests)
// ============================================================================

// CreateExtensionRequest tạo yêu cầu khi học viên chưa có yêu cầu đang chờ cho bài (khoá advisory theo bài + học viên).
func (r *AssignmentManageRepository) CreateExtensionRequest(ctx context.Context, req *model.ExtensionRequest) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))",
			"extension_request:"+req.AssignmentID.String()+":"+req.StudentID.String()).Error; err != nil {
			return err
		}
		var n int64
		if err := tx.Model(&model.ExtensionRequest{}).
			Where("assignment_id = ? AND student_id = ? AND status = ?", req.AssignmentID, req.StudentID, model.ExtensionPending).
			Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrExtensionRequestExists
		}
		return tx.Omit("Assignment", "Student", "Reviewer").Create(req).Error
	})
}

// GetExtensionRequest: yêu cầu còn sống theo id (nil khi không có).
func (r *AssignmentManageRepository) GetExtensionRequest(ctx context.Context, id uuid.UUID) (*model.ExtensionRequest, error) {
	var er model.ExtensionRequest
	err := r.db.WithContext(ctx).First(&er, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &er, nil
}

// ExtensionRequestRow: yêu cầu gia hạn kèm tên học viên.
type ExtensionRequestRow struct {
	model.ExtensionRequest
	FullName *string
	UserName string
}

// ListExtensionRequests: yêu cầu của bài (studentID khác nil = chỉ của học viên đó; status rỗng = mọi trạng thái), mới nhất trước.
func (r *AssignmentManageRepository) ListExtensionRequests(ctx context.Context, assignmentID uuid.UUID, studentID *uuid.UUID, status string) ([]ExtensionRequestRow, error) {
	q := r.db.WithContext(ctx).Table("extension_requests er").
		Select("er.*, u.full_name, u.user_name").
		Joins("JOIN users u ON u.id = er.student_id").
		Where("er.assignment_id = ? AND er.deleted_at IS NULL", assignmentID)
	if studentID != nil {
		q = q.Where("er.student_id = ?", *studentID)
	}
	if status != "" {
		q = q.Where("er.status = ?", status)
	}
	var rows []ExtensionRequestRow
	err := q.Order("er.created_at DESC, er.id DESC").Limit(500).Scan(&rows).Error
	return rows, err
}

// DecideExtensionRequest duyệt/từ chối yêu cầu CHỈ KHI còn pending (UPDATE có điều kiện). changed=false: đã được quyết định.
func (r *AssignmentManageRepository) DecideExtensionRequest(ctx context.Context, id uuid.UUID, status model.ExtensionRequestStatus,
	reviewer uuid.UUID, note *string, approvedUntil *time.Time, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Model(&model.ExtensionRequest{}).
		Where("id = ? AND status = ?", id, model.ExtensionPending).
		Updates(map[string]interface{}{
			"status": status, "reviewed_by": reviewer, "reviewed_at": now, "review_note": note,
			"approved_until": approvedUntil, "updated_at": now,
		})
	return res.RowsAffected > 0, res.Error
}

// ApprovedExtensionUntil: hạn mới muộn nhất đã duyệt cho học viên ở bài (nil khi không có).
func (r *AssignmentManageRepository) ApprovedExtensionUntil(ctx context.Context, assignmentID, studentID uuid.UUID) (*time.Time, error) {
	var until []time.Time
	err := r.db.WithContext(ctx).Raw(`SELECT max(approved_until) FROM extension_requests
		WHERE assignment_id = ? AND student_id = ? AND status = 'approved' AND deleted_at IS NULL AND approved_until IS NOT NULL
		HAVING max(approved_until) IS NOT NULL`, assignmentID, studentID).Scan(&until).Error
	if err != nil || len(until) == 0 {
		return nil, err
	}
	return &until[0], nil
}

// ApprovedExtensionUntilByAssignment: hạn riêng muộn nhất đã duyệt của học viên theo từng bài (bài không có gia hạn thì
// vắng khoá). Một truy vấn cho cả trang danh sách bài tập.
func (r *AssignmentManageRepository) ApprovedExtensionUntilByAssignment(ctx context.Context, studentID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]time.Time, error) {
	out := make(map[uuid.UUID]time.Time, len(assignmentIDs))
	if len(assignmentIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		AssignmentID uuid.UUID
		Until        time.Time
	}
	err := r.db.WithContext(ctx).Raw(`SELECT assignment_id, max(approved_until) AS until FROM extension_requests
		WHERE student_id = ? AND assignment_id IN ? AND status = 'approved' AND deleted_at IS NULL AND approved_until IS NOT NULL
		GROUP BY assignment_id`, studentID, assignmentIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.AssignmentID] = row.Until
	}
	return out, nil
}

// ============================================================================
// Báo phụ huynh khi quá hạn chưa nộp
// ============================================================================

// OverdueClaim: một (bài, học viên) vừa được job nhận để báo phụ huynh.
type OverdueClaim struct {
	AssignmentID uuid.UUID
	StudentID    uuid.UUID
	Title        string
	ClassID      uuid.UUID
	EndTime      time.Time
}

// ClaimOverdueNotices nhận tối đa limit cặp (bài, học viên) quá hạn (end_time + ân hạn đã qua, end_time trong cửa sổ since)
// mà học viên đang học chưa nộp bài nào, không có gia hạn đã duyệt còn hiệu lực, và chưa từng được báo. Dòng dấu được
// INSERT ... ON CONFLICT DO NOTHING RETURNING trong cùng câu lệnh: nhiều instance chạy cùng lúc thì mỗi cặp chỉ một instance
// nhận được (báo đúng một lần). Lớp đã lưu trữ / đã xoá không tính.
func (r *AssignmentManageRepository) ClaimOverdueNotices(ctx context.Context, now, since time.Time, limit int) ([]OverdueClaim, error) {
	var claimed []struct {
		AssignmentID uuid.UUID
		StudentID    uuid.UUID
	}
	err := r.db.WithContext(ctx).Raw(`
WITH due AS (
  SELECT a.id, COALESCE(a.class_id, ls.class_id) AS class_id, a.end_time,
         make_interval(mins => GREATEST(a.grace_period_minutes, 0)::int) AS grace
  FROM assignments a
  LEFT JOIN livestream_sessions ls ON ls.id = a.session_id AND ls.deleted_at IS NULL
  JOIN classes c ON c.id = COALESCE(a.class_id, ls.class_id) AND c.deleted_at IS NULL AND c.status <> 'archived'
  WHERE a.deleted_at IS NULL AND a.is_published AND a.end_time IS NOT NULL
    AND a.end_time + make_interval(mins => GREATEST(a.grace_period_minutes, 0)::int) < @now
    AND a.end_time + make_interval(mins => GREATEST(a.grace_period_minutes, 0)::int) > @since
),
missing AS (
  SELECT d.id AS assignment_id, sc.student_id
  FROM due d
  JOIN student_classes sc ON sc.class_id = d.class_id AND `+scActive+`
  JOIN users u ON u.id = sc.student_id AND u.deleted_at IS NULL
  LEFT JOIN LATERAL (
    SELECT max(er.approved_until) AS until FROM extension_requests er
    WHERE er.assignment_id = d.id AND er.student_id = sc.student_id AND er.status = 'approved' AND er.deleted_at IS NULL
  ) ext ON TRUE
  WHERE NOT EXISTS (SELECT 1 FROM submissions s WHERE s.assignment_id = d.id AND s.user_id = sc.student_id AND s.deleted_at IS NULL)
    -- Hạn của học viên = max(end_time, hạn riêng đã duyệt) + ân hạn: chỉ báo khi hạn đó đã qua.
    AND GREATEST(d.end_time, COALESCE(ext.until, d.end_time)) + d.grace < @now
    AND NOT EXISTS (SELECT 1 FROM assignment_overdue_parent_notices n WHERE n.assignment_id = d.id AND n.student_id = sc.student_id)
  LIMIT @limit
)
INSERT INTO assignment_overdue_parent_notices (assignment_id, student_id, parent_count, created_at)
SELECT assignment_id, student_id, 0, @now FROM missing
ON CONFLICT DO NOTHING
RETURNING assignment_id, student_id`, map[string]interface{}{"now": now, "since": since, "limit": limit}).Scan(&claimed).Error
	if err != nil || len(claimed) == 0 {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(claimed))
	seen := map[uuid.UUID]bool{}
	for _, c := range claimed {
		if !seen[c.AssignmentID] {
			seen[c.AssignmentID] = true
			ids = append(ids, c.AssignmentID)
		}
	}
	var meta []struct {
		ID      uuid.UUID
		Title   string
		ClassID uuid.UUID
		EndTime time.Time
	}
	if err := r.db.WithContext(ctx).Raw(`SELECT a.id, a.title, COALESCE(a.class_id, ls.class_id) AS class_id, a.end_time
		FROM assignments a LEFT JOIN livestream_sessions ls ON ls.id = a.session_id WHERE a.id IN ?`, ids).Scan(&meta).Error; err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]int{}
	for i, m := range meta {
		byID[m.ID] = i
	}
	out := make([]OverdueClaim, 0, len(claimed))
	for _, c := range claimed {
		i, ok := byID[c.AssignmentID]
		if !ok {
			continue
		}
		out = append(out, OverdueClaim{AssignmentID: c.AssignmentID, StudentID: c.StudentID, Title: meta[i].Title, ClassID: meta[i].ClassID, EndTime: meta[i].EndTime})
	}
	return out, nil
}

// SetOverdueNoticeParentCount ghi số phụ huynh đã được báo cho một cặp (để tra cứu/vận hành).
func (r *AssignmentManageRepository) SetOverdueNoticeParentCount(ctx context.Context, assignmentID, studentID uuid.UUID, n int) error {
	return r.db.WithContext(ctx).Model(&model.AssignmentOverdueParentNotice{}).
		Where("assignment_id = ? AND student_id = ?", assignmentID, studentID).Update("parent_count", n).Error
}

// ParentsToNotify: phụ huynh đang liên kết (active) được con cho xem tiến độ (can_view_progress) của từng học viên.
func (r *AssignmentManageRepository) ParentsToNotify(ctx context.Context, studentIDs []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	out := map[uuid.UUID][]uuid.UUID{}
	if len(studentIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		StudentUserID uuid.UUID
		ParentUserID  uuid.UUID
	}
	if err := r.db.WithContext(ctx).Model(&model.ParentStudentRelation{}).
		Select("student_user_id, parent_user_id").
		Where("student_user_id IN ? AND status = ? AND can_view_progress = ?", studentIDs, model.ParentStudentStatusActive, true).
		Where("EXISTS (SELECT 1 FROM users pu WHERE pu.id = parent_student_relations.parent_user_id AND pu.deleted_at IS NULL)").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.StudentUserID] = append(out[r.StudentUserID], r.ParentUserID)
	}
	return out, nil
}

// UserDisplayNames: tên hiển thị (full_name, không có thì user_name) của các user.
func (r *AssignmentManageRepository) UserDisplayNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID       uuid.UUID
		FullName *string
		UserName string
	}
	if err := r.db.WithContext(ctx).Unscoped().Model(&model.User{}).Select("id, full_name, user_name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, u := range rows {
		name := u.UserName
		if u.FullName != nil && strings.TrimSpace(*u.FullName) != "" {
			name = strings.TrimSpace(*u.FullName)
		}
		out[u.ID] = name
	}
	return out, nil
}

// ============================================================================
// Chấm lại khi đổi test case
// ============================================================================

// MarkLatestForRegrade đánh dấu chấm lại cho bài code MỚI NHẤT (đã có kết quả) của từng người nộp bài. Bài đang có dấu được
// đặt lại mốc (để runner đang chấm dở biết bộ test đã đổi: ClearRegradeMark so mốc), bài chưa có dấu được đánh dấu theo lô
// batch dòng, thứ tự user_id cố định, lặp tới khi hết — không bỏ sót ai. Trả tổng số bài có dấu mới.
func (r *AssignmentManageRepository) MarkLatestForRegrade(ctx context.Context, assignmentID uuid.UUID, judgeable []string, now time.Time, batch int) (int64, error) {
	bumped := r.db.WithContext(ctx).Exec(`UPDATE submissions SET regrade_requested_at = @now
WHERE assignment_id = @aid AND regrade_requested_at IS NOT NULL AND deleted_at IS NULL`,
		map[string]interface{}{"now": now, "aid": assignmentID})
	if bumped.Error != nil {
		return 0, bumped.Error
	}
	total := bumped.RowsAffected
	for {
		res := r.db.WithContext(ctx).Exec(`
UPDATE submissions SET regrade_requested_at = @now
WHERE id IN (
  SELECT id FROM (
    SELECT DISTINCT ON (user_id) id, user_id, language, verdict, regrade_requested_at FROM submissions
    WHERE assignment_id = @aid AND deleted_at IS NULL
    ORDER BY user_id, created_at DESC, id DESC
  ) latest
  WHERE lower(trim(latest.language)) IN @judge AND latest.verdict <> 'pending' AND latest.regrade_requested_at IS NULL
  ORDER BY latest.user_id
  LIMIT @limit
)`, map[string]interface{}{"now": now, "aid": assignmentID, "judge": judgeable, "limit": batch})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if res.RowsAffected < int64(batch) {
			return total, nil
		}
	}
}

// RegradeMark: một bài nộp đang chờ chấm lại và mốc đánh dấu (để chỉ xoá đúng dấu đã đọc).
type RegradeMark struct {
	ID                 uuid.UUID
	RegradeRequestedAt time.Time
}

// ListRegradeMarks: bài nộp của bài đang chờ chấm lại, cũ nhất trước, tối đa limit.
func (r *AssignmentManageRepository) ListRegradeMarks(ctx context.Context, assignmentID uuid.UUID, limit int) ([]RegradeMark, error) {
	var rows []RegradeMark
	err := r.db.WithContext(ctx).Raw(`SELECT id, regrade_requested_at FROM submissions
		WHERE assignment_id = ? AND regrade_requested_at IS NOT NULL AND deleted_at IS NULL
		ORDER BY regrade_requested_at ASC, created_at ASC, id LIMIT ?`, assignmentID, limit).Scan(&rows).Error
	return rows, err
}

// ClearRegradeMark xoá dấu chấm lại nếu vẫn là dấu markedAt (bị đánh dấu lại trong lúc chấm thì giữ để chấm lượt sau).
func (r *AssignmentManageRepository) ClearRegradeMark(ctx context.Context, submissionID uuid.UUID, markedAt time.Time) error {
	return r.db.WithContext(ctx).Exec(`UPDATE submissions SET regrade_requested_at = NULL WHERE id = ? AND regrade_requested_at = ?`,
		submissionID, markedAt).Error
}

// AssignmentsWithRegradeMarks: các bài còn bài nộp chờ chấm lại (cho job quét phục hồi sau khi tiến trình chết).
func (r *AssignmentManageRepository) AssignmentsWithRegradeMarks(ctx context.Context, limit int) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`SELECT DISTINCT assignment_id FROM submissions
		WHERE regrade_requested_at IS NOT NULL AND deleted_at IS NULL LIMIT ?`, limit).Scan(&ids).Error
	return ids, err
}

// ClassName: tên lớp ("" khi không có).
func (r *AssignmentManageRepository) ClassName(ctx context.Context, classID uuid.UUID) (string, error) {
	var names []string
	err := r.db.WithContext(ctx).Raw(`SELECT name FROM classes WHERE id = ? AND deleted_at IS NULL`, classID).Scan(&names).Error
	if err != nil || len(names) == 0 {
		return "", err
	}
	return names[0], nil
}

// RevokeSubmissionIfClosedBefore: xoá mềm bài nộp khi bài đã đóng sớm (closed_at <= created_at của bài nộp) và học viên
// không có hạn riêng đã duyệt còn hiệu lực. true = đã xoá.
func (r *AssignmentManageRepository) RevokeSubmissionIfClosedBefore(ctx context.Context, submissionID uuid.UUID, now time.Time) (bool, error) {
	res := r.db.WithContext(ctx).Exec(`
UPDATE submissions s SET deleted_at = @now
FROM assignments a
WHERE s.id = @sid AND s.deleted_at IS NULL AND a.id = s.assignment_id
  AND a.closed_at IS NOT NULL AND a.closed_at <= s.created_at
  AND NOT EXISTS (SELECT 1 FROM extension_requests er WHERE er.assignment_id = a.id AND er.student_id = s.user_id
                  AND er.status = 'approved' AND er.deleted_at IS NULL AND er.approved_until > @now)`,
		map[string]interface{}{"sid": submissionID, "now": now})
	return res.RowsAffected > 0, res.Error
}

// DeleteOverdueNotice gỡ dấu "đã báo phụ huynh" (gửi thông báo lỗi): lần quét sau thử lại.
func (r *AssignmentManageRepository) DeleteOverdueNotice(ctx context.Context, assignmentID, studentID uuid.UUID) error {
	return r.db.WithContext(ctx).Exec(`DELETE FROM assignment_overdue_parent_notices WHERE assignment_id = ? AND student_id = ?`,
		assignmentID, studentID).Error
}

// JobStartedAt: mốc lần đầu job name chạy trên DB này (ghi một lần, nhiều instance cùng ghi thì giữ dòng đầu tiên).
func (r *AssignmentManageRepository) JobStartedAt(ctx context.Context, name string, now time.Time) (time.Time, error) {
	if err := r.db.WithContext(ctx).Exec(`INSERT INTO assignment_job_markers (name, started_at) VALUES (?, ?) ON CONFLICT (name) DO NOTHING`,
		name, now).Error; err != nil {
		return time.Time{}, err
	}
	var at []time.Time
	if err := r.db.WithContext(ctx).Raw(`SELECT started_at FROM assignment_job_markers WHERE name = ?`, name).Scan(&at).Error; err != nil {
		return time.Time{}, err
	}
	if len(at) == 0 {
		return now, nil
	}
	return at[0], nil
}

// CountFinalGrades: số điểm đã chốt còn sống của bài (chấm lại không sửa các điểm này).
func (r *AssignmentManageRepository) CountFinalGrades(ctx context.Context, assignmentID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.Grade{}).Where("assignment_id = ? AND is_final", assignmentID).Count(&n).Error
	return n, err
}
