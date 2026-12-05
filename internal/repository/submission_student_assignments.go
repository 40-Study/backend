package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// Bài tập theo LỚP của một học sinh (cho màn "Bài tập" của phụ huynh). Danh sách được dựng từ bài tập của các lớp
// học sinh đang theo học, KHÔNG từ bài đã nộp: dựng từ bài nộp thì bài quá hạn mà chưa từng nộp biến mất khỏi mắt
// phụ huynh, đúng loại bài họ cần thấy nhất (QA3 P-01).

// StudentAssignmentStats đếm trên TOÀN BỘ bài tập của lớp (không chỉ trang hiện tại).
type StudentAssignmentStats struct {
	Total      int64
	Completed  int64
	InProgress int64
	// PendingReview/NeedsRetry (QA5 Q5-PG-13): InProgress tách đôi — bài nộp tốt nhất còn `pending` (đến lượt giảng
	// viên chấm) và bài nộp chưa đạt (con cần làm lại). PendingReview + NeedsRetry == InProgress.
	PendingReview int64
	NeedsRetry    int64
	NotStarted    int64
	Overdue       int64
}

// studentClassAssignments: bài tập đã xuất bản của mọi lớp (chưa xoá) mà học sinh đang là thành viên active.
// Không cắt theo ngày vào lớp: học sinh vào lớp sau hạn nộp vẫn thấy bài đó là quá hạn.
func (r *SubmissionRepository) studentClassAssignments(ctx context.Context, studentID uuid.UUID) *gorm.DB {
	activeClassIDs := r.db.Table("student_classes sc").
		Select("sc.class_id").
		Joins("JOIN classes c ON c.id = sc.class_id AND c.deleted_at IS NULL").
		Where("sc.student_id = ? AND sc.status = ?", studentID, "active")
	return r.db.WithContext(ctx).Model(&model.Assignment{}).
		Where("assignments.is_published = ?", true).
		Where("assignments.class_id IN (?)", activeClassIDs)
}

// Giá trị lọc `status` của danh sách bài tập phụ huynh — đúng các trạng thái buildChildAssignmentDto trả.
const (
	StudentAssignmentNotStarted = "not_started"
	StudentAssignmentInProgress = "in_progress"
	StudentAssignmentCompleted  = "completed"
	StudentAssignmentOverdue    = "overdue"
)

// studentAssignmentStatusWhere: điều kiện SQL (trên alias `s` của studentSubmissionSummary) cho từng trạng thái.
// PHẢI cùng quy tắc với buildChildAssignmentDto và StudentClassAssignmentStats, nếu không bài lọc ra sẽ hiện trạng
// thái khác với bộ lọc đã chọn.
// Mỗi điều kiện có đúng 0 hoặc 1 tham số `?` là thời điểm `now`.
var studentAssignmentStatusWhere = map[string]struct {
	sql     string
	usesNow bool
}{
	StudentAssignmentCompleted:  {"s.accepted", false},
	StudentAssignmentInProgress: {"s.assignment_id IS NOT NULL AND NOT s.accepted", false},
	StudentAssignmentNotStarted: {"s.assignment_id IS NULL AND (assignments.end_time IS NULL OR assignments.end_time >= ?)", true},
	StudentAssignmentOverdue:    {"s.assignment_id IS NULL AND assignments.end_time < ?", true},
}

// IsStudentAssignmentStatus báo `status` có phải giá trị lọc hợp lệ không (service trả 400 nếu không).
func IsStudentAssignmentStatus(status string) bool {
	_, ok := studentAssignmentStatusWhere[status]
	return ok
}

// studentSubmissionSummary: mỗi bài tập học sinh đã nộp một dòng — có bài accepted chưa, và verdict của bài nộp "tốt
// nhất" (nhiều test qua nhất, hoà thì mới nhất), cùng quy tắc buildChildAssignmentDto.
func (r *SubmissionRepository) studentSubmissionSummary(studentID uuid.UUID) *gorm.DB {
	return r.db.Table("submissions s0").
		Select(`s0.assignment_id,
			BOOL_OR(s0.verdict = ?) AS accepted,
			(SELECT b.verdict FROM submissions b WHERE b.assignment_id = s0.assignment_id AND b.user_id = s0.user_id AND b.deleted_at IS NULL
			 ORDER BY b.score DESC, b.test_cases_passed DESC, b.created_at DESC LIMIT 1) AS best_verdict`, model.VerdictAccepted).
		Where("s0.user_id = ? AND s0.deleted_at IS NULL", studentID).
		Group("s0.assignment_id, s0.user_id")
}

// ListStudentClassAssignments trả một trang bài tập (hạn nộp mới nhất trước, bài không hạn cuối) kèm lớp. `status`
// rỗng = mọi bài; khác rỗng thì lọc bằng SQL TRƯỚC khi đếm và phân trang, nên total là tổng SAU lọc (lọc ở Go sau khi
// lấy trang sẽ làm total và số trang sai).
func (r *SubmissionRepository) ListStudentClassAssignments(ctx context.Context, studentID uuid.UUID, status string, now time.Time, page, pageSize int) ([]model.Assignment, int64, error) {
	query := r.studentClassAssignments(ctx, studentID)
	if status != "" {
		where, ok := studentAssignmentStatusWhere[status]
		if !ok {
			return nil, 0, fmt.Errorf("unknown assignment status %q", status)
		}
		var args []interface{}
		if where.usesNow {
			args = append(args, now)
		}
		query = query.Joins("LEFT JOIN (?) s ON s.assignment_id = assignments.id", r.studentSubmissionSummary(studentID)).
			Where(where.sql, args...)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	var assignments []model.Assignment
	// Select("assignments.*") chỉ đặt SAU Count: khi có JOIN, cột của `s` không được lẫn vào model bài tập.
	err := utils.ApplyPagination(query, page, pageSize).
		Select("assignments.*").
		Preload("Class").
		Order("assignments.end_time DESC NULLS LAST, assignments.created_at DESC, assignments.id").
		Find(&assignments).Error
	return assignments, total, err
}

// FindStudentClassAssignment: một bài tập trong ĐÚNG phạm vi của danh sách (đã xuất bản, thuộc lớp học sinh đang học,
// chưa xoá) kèm lớp; nil nếu ngoài phạm vi — bản nháp hay bài của lớp khác đều là "không thấy" (404), không lộ việc
// bài đó có tồn tại.
func (r *SubmissionRepository) FindStudentClassAssignment(ctx context.Context, studentID, assignmentID uuid.UUID) (*model.Assignment, error) {
	var a model.Assignment
	err := r.studentClassAssignments(ctx, studentID).
		Where("assignments.id = ?", assignmentID).
		Preload("Class").
		First(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ListUserSubmissionsForAssignments trả mọi bài nộp của userID cho các bài tập đã cho (mới nhất trước).
func (r *SubmissionRepository) ListUserSubmissionsForAssignments(ctx context.Context, userID uuid.UUID, assignmentIDs []uuid.UUID) ([]model.Submission, error) {
	if len(assignmentIDs) == 0 {
		return nil, nil
	}
	var submissions []model.Submission
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND assignment_id IN ?", userID, assignmentIDs).
		Order("created_at DESC").
		Find(&submissions).Error
	return submissions, err
}

// StudentClassAssignmentStats đếm theo trạng thái: completed = có bài nộp accepted; in_progress = đã nộp nhưng chưa
// accepted; chưa nộp thì overdue khi quá hạn (end_time < now), còn lại not_started. Cùng quy tắc với
// ParentDashboardService.childAssignmentStatus.
func (r *SubmissionRepository) StudentClassAssignmentStats(ctx context.Context, studentID uuid.UUID, now time.Time) (StudentAssignmentStats, error) {
	// best_verdict lấy từ studentSubmissionSummary — cùng quy tắc buildChildAssignmentDto, để ô thống kê khớp trạng
	// thái từng dòng.
	var out StudentAssignmentStats
	err := r.studentClassAssignments(ctx, studentID).
		Joins("LEFT JOIN (?) s ON s.assignment_id = assignments.id", r.studentSubmissionSummary(studentID)).
		Select(`COUNT(*) AS total,
			COUNT(*) FILTER (WHERE s.accepted) AS completed,
			COUNT(*) FILTER (WHERE s.assignment_id IS NOT NULL AND NOT s.accepted) AS in_progress,
			COUNT(*) FILTER (WHERE s.assignment_id IS NOT NULL AND NOT s.accepted AND (s.best_verdict IS NULL OR s.best_verdict = 'pending')) AS pending_review,
			COUNT(*) FILTER (WHERE s.assignment_id IS NOT NULL AND NOT s.accepted AND s.best_verdict IS NOT NULL AND s.best_verdict <> 'pending') AS needs_retry,
			COUNT(*) FILTER (WHERE s.assignment_id IS NULL AND (assignments.end_time IS NULL OR assignments.end_time >= ?)) AS not_started,
			COUNT(*) FILTER (WHERE s.assignment_id IS NULL AND assignments.end_time < ?) AS overdue`, now, now).
		Scan(&out).Error
	return out, err
}

// MySubmissionSummary: bài nộp MỚI NHẤT (được tính) của người gọi cho một bài tập, kèm điểm của lần chấm mới nhất (nếu
// đã chấm). Bài nộp `system_error` (Judge0 không chấm được, không phải kết luận về code) không được tính: chọn bài
// được tính mới nhất, không có thì bài tập không có khoá. Score/MaxScore nil = chưa có điểm (contract C1).
type MySubmissionSummary struct {
	AssignmentID uuid.UUID
	ID           uuid.UUID
	SubmittedAt  time.Time
	Score        *decimal.Decimal
	MaxScore     *decimal.Decimal
}

// ListMySubmissionSummaries trả, theo assignment_id, bài nộp mới nhất được tính (bỏ `system_error`) của userID trong số
// assignmentIDs (bài nào chưa nộp thì không có khoá). Một truy vấn cho cả trang, không N+1.
func (r *SubmissionRepository) ListMySubmissionSummaries(ctx context.Context, userID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]MySubmissionSummary, error) {
	out := make(map[uuid.UUID]MySubmissionSummary, len(assignmentIDs))
	if len(assignmentIDs) == 0 {
		return out, nil
	}
	var rows []MySubmissionSummary
	err := r.db.WithContext(ctx).Raw(`SELECT DISTINCT ON (s.assignment_id)
			s.assignment_id AS assignment_id, s.id AS id, s.created_at AS submitted_at, g.score AS score, g.max_score AS max_score
		FROM submissions s
		LEFT JOIN LATERAL (
			SELECT score, max_score FROM grades
			WHERE student_id = s.user_id AND assignment_id = s.assignment_id AND is_final = TRUE AND deleted_at IS NULL
			ORDER BY graded_at DESC, created_at DESC LIMIT 1
		) g ON TRUE
		WHERE s.user_id = ? AND s.assignment_id IN ? AND s.deleted_at IS NULL AND s.verdict IS DISTINCT FROM 'system_error'
		ORDER BY s.assignment_id, s.created_at DESC`, userID, assignmentIDs).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.AssignmentID] = row
	}
	return out, nil
}
