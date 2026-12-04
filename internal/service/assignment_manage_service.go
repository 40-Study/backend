package service

// assignment_manage_service.go: quản lý bài tập của giảng viên — trang "Việc cần làm", danh sách bài có lọc, thống kê một
// bài, danh sách học viên của bài (tab Bài nộp / Chưa nộp), nhắc nộp, chốt điểm hàng loạt, gia hạn / đóng / nhân bản,
// chấm lại khi đổi test case, gia hạn từng học viên, báo phụ huynh khi quá hạn.
//
// Quyền (một định nghĩa với phần còn lại của bài tập):
//   - Phạm vi "Việc cần làm" và danh sách: chỉ bài người gọi là CHỦ (AssignmentRepository.CanManage: host phiên live, giảng
//     viên lớp, giảng viên chủ khoá). Admin không được nới phạm vi ở đây (trang việc của chính mình).
//   - Thao tác GHI trên một bài (nhắc, gia hạn, đóng, nhân bản, chấm lại, duyệt gia hạn): CanManage hoặc admin.
//   - ĐỌC số liệu một bài (thống kê, danh sách học viên, lịch sử nhắc, danh sách gia hạn): như trên, hoặc chủ/quản trị tổ
//     chức của lớp (CanSeeAnswerKey) — cùng luật đọc bài nộp để chấm (R4).
//   - Người xem được bài (học viên) mà không có quyền: 403; không xem được (hoặc bài không tồn tại): 404, không dò được id.
//   - Chốt điểm: thêm quyền chấm sổ điểm lớp (GradeService, khoá lớp, lớp chưa chốt tổng kết).

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

const (
	// todoStuckPendingAfter: bài code còn pending lâu hơn mốc này là kẹt (mọi lần chấm bình thường xong trong vài phút).
	todoStuckPendingAfter = 15 * time.Minute
	// todoDueSoonWindow: "sắp tới hạn" = hạn nộp trong 48 giờ tới.
	todoDueSoonWindow = 48 * time.Hour
	// todoOverdueLookback: "quá hạn còn người chưa nộp" chỉ xét bài quá hạn trong 14 ngày gần nhất (bài cũ hơn không còn là
	// việc cần làm, vẫn lọc được ở danh sách với status=past_due).
	todoOverdueLookback = 14 * 24 * time.Hour
	todoDefaultLimit    = 20
	todoMaxLimit        = 100
)

var (
	errManageAssignmentNotFound = apperr.NotFound("Không tìm thấy bài tập.")
	errManageAssignmentDenied   = apperr.ForbiddenCode("ERR_FORBIDDEN", "Bạn không có quyền quản lý bài tập này.")
	errManageNoClass            = apperr.ConflictCode("ASSIGNMENT_NO_CLASS", "Bài tập không gắn với lớp nào nên không có danh sách học viên.")
	errManageNotPublished       = apperr.ConflictCode("ASSIGNMENT_NOT_PUBLISHED", "Bài tập chưa công bố.")
	errManageInvalidTime        = apperr.BadRequestCode("ERR_INVALID_TIME", "Thời điểm phải theo định dạng RFC3339, ví dụ 2026-12-31T23:59:00+07:00.")
	errManageDueInPast          = apperr.BadRequestCode("ERR_DUE_DATE_IN_PAST", ErrDueDateInPast.Error())
	errManageInvalidFilter      = apperr.BadRequestCode("ERR_INVALID_FILTER", "Bộ lọc không hợp lệ.")
)

// assignmentNotifier: phần NotificationService cần ở đây (bản ghi in-app + sự kiện realtime).
type assignmentNotifier interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

// submissionRejudger: chấm lại một bài code theo bộ test hiện tại (SubmissionService.RejudgeCodeSubmission).
type submissionRejudger interface {
	RejudgeCodeSubmission(ctx context.Context, submissionID uuid.UUID) error
}

// assignmentGradeFinalizer: chốt điểm bài tập vào sổ điểm lớp (GradeService.FinalizeAssignmentGrades).
type assignmentGradeFinalizer interface {
	FinalizeAssignmentGrades(ctx context.Context, classID, actorID uuid.UUID, in AssignmentFinalizeInput) (*dto.AssignmentFinalizeResultDTO, error)
	SetAssignmentZeroGrades(ctx context.Context, classID, actorID uuid.UUID, in AssignmentFinalizeInput) (*dto.ZeroGradesResultDTO, error)
	ClearAssignmentZeroGrades(ctx context.Context, classID, actorID, assignmentID uuid.UUID, studentIDs []uuid.UUID) (*dto.ZeroGradesResultDTO, error)
}

type AssignmentManageService struct {
	repo        *repository.AssignmentManageRepository
	assignments *AssignmentService
	testCases   repository.TestCaseRepositoryInterface
	grades      assignmentGradeFinalizer
	notifier    assignmentNotifier
	regrade     *assignmentRegrader
	now         func() time.Time
}

func NewAssignmentManageService(repo *repository.AssignmentManageRepository, assignments *AssignmentService,
	testCases repository.TestCaseRepositoryInterface, grades assignmentGradeFinalizer, notifier assignmentNotifier,
	rejudger submissionRejudger, locker SweepLocker) *AssignmentManageService {
	s := &AssignmentManageService{repo: repo, assignments: assignments, testCases: testCases, grades: grades, notifier: notifier, now: time.Now}
	s.regrade = newAssignmentRegrader(repo, rejudger, locker)
	return s
}

// ============================================================================
// Quyền
// ============================================================================

// authorizeManage: CanManage hoặc admin. Xem được mà không quản lý: 403; không xem được: 404.
func (s *AssignmentManageService) authorizeManage(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*model.Assignment, error) {
	ok, err := s.assignments.CanManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	return s.loadAuthorized(ctx, assignmentID, actorID, isAdmin, ok)
}

// authorizeRead: như authorizeManage, hoặc chủ/quản trị tổ chức của lớp (chỉ đọc).
func (s *AssignmentManageService) authorizeRead(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*model.Assignment, error) {
	ok, err := s.assignments.CanSeeAnswerKey(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	return s.loadAuthorized(ctx, assignmentID, actorID, isAdmin, ok)
}

func (s *AssignmentManageService) loadAuthorized(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin, allowed bool) (*model.Assignment, error) {
	if !allowed {
		view, err := s.assignments.CanView(ctx, assignmentID, actorID, isAdmin)
		if err != nil {
			return nil, err
		}
		if view {
			return nil, errManageAssignmentDenied
		}
		return nil, errManageAssignmentNotFound
	}
	a, err := s.assignments.repo.GetByID(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, errManageAssignmentNotFound
	}
	return a, nil
}

// classOf: lớp của bài (class_id, hoặc lớp của phiên live); bài không gắn lớp -> ASSIGNMENT_NO_CLASS.
func (s *AssignmentManageService) classOf(ctx context.Context, assignmentID uuid.UUID) (uuid.UUID, error) {
	id, err := s.repo.AssignmentClassID(ctx, assignmentID)
	if err != nil {
		return uuid.Nil, err
	}
	if id == nil {
		return uuid.Nil, errManageNoClass
	}
	return *id, nil
}

// ============================================================================
// Việc cần làm + danh sách
// ============================================================================

func clampTodoLimit(limit int) int {
	switch {
	case limit <= 0:
		return todoDefaultLimit
	case limit > todoMaxLimit:
		return todoMaxLimit
	}
	return limit
}

func toTeacherAssignmentItem(r repository.ManagedAssignmentRow) dto.TeacherAssignmentItem {
	notSubmitted := r.StudentCount - r.SubmittedCount
	if notSubmitted < 0 {
		notSubmitted = 0
	}
	return dto.TeacherAssignmentItem{
		TeacherAssignmentRef: dto.TeacherAssignmentRef{
			ID: r.ID, Title: r.Title, Type: r.Type, Kind: r.Kind, Status: r.Status, ClassID: r.ClassID, ClassName: r.ClassName,
			SessionID: r.SessionID, StartTime: utcPtr(r.StartTime), EndTime: utcPtr(r.EndTime), ClosedAt: utcPtr(r.ClosedAt),
		},
		IsPublished: r.IsPublished, CreatedAt: r.CreatedAt.UTC(),
		StudentCount: r.StudentCount, SubmittedCount: r.SubmittedCount, NotSubmittedCount: notSubmitted,
		UnresolvedMissingCount: r.UnresolvedMissingCount,
		AwaitingFinalization:   r.AwaitingCount, NeedsManualGrading: r.ManualCount, FinalizedCount: r.FinalizedCount,
		StuckPendingCount: r.StuckPendingCount, JudgeErrorCount: r.JudgeErrorCount, PendingExtensionCount: r.PendingExtensionCount,
	}
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// todoBuckets chia các bài (đã gộp số liệu) vào các nhóm việc. Một bài có thể ở nhiều nhóm.
type todoBuckets struct {
	awaiting, overdue, dueSoon, stuck, unpublished []repository.ManagedAssignmentRow
}

func splitTodo(rows []repository.ManagedAssignmentRow, now time.Time) todoBuckets {
	var b todoBuckets
	for _, r := range rows {
		if r.AwaitingCount > 0 || r.ManualCount > 0 {
			b.awaiting = append(b.awaiting, r)
		}
		if r.StuckPendingCount > 0 || r.JudgeErrorCount > 0 {
			b.stuck = append(b.stuck, r)
		}
		if !r.IsPublished || r.Status == "scheduled" {
			b.unpublished = append(b.unpublished, r)
			continue
		}
		if r.EndTime != nil && r.EndTime.Before(now) && r.EndTime.After(now.Add(-todoOverdueLookback)) && r.UnresolvedMissingCount > 0 {
			b.overdue = append(b.overdue, r)
		}
		open := r.ClosedAt == nil || r.ClosedAt.After(now)
		if open && r.EndTime != nil && !r.EndTime.Before(now) && r.EndTime.Before(now.Add(todoDueSoonWindow)) {
			b.dueSoon = append(b.dueSoon, r)
		}
	}
	sort.SliceStable(b.awaiting, func(i, j int) bool {
		return b.awaiting[i].AwaitingCount+b.awaiting[i].ManualCount > b.awaiting[j].AwaitingCount+b.awaiting[j].ManualCount
	})
	sort.SliceStable(b.overdue, func(i, j int) bool { return b.overdue[i].EndTime.After(*b.overdue[j].EndTime) })
	sort.SliceStable(b.dueSoon, func(i, j int) bool { return b.dueSoon[i].EndTime.Before(*b.dueSoon[j].EndTime) })
	sort.SliceStable(b.stuck, func(i, j int) bool {
		return b.stuck[i].StuckPendingCount+b.stuck[i].JudgeErrorCount > b.stuck[j].StuckPendingCount+b.stuck[j].JudgeErrorCount
	})
	sort.SliceStable(b.unpublished, func(i, j int) bool { return b.unpublished[i].CreatedAt.After(b.unpublished[j].CreatedAt) })
	return b
}

func todoBucketOf(rows []repository.ManagedAssignmentRow, limit int) dto.TodoBucket[dto.TeacherAssignmentItem] {
	out := dto.TodoBucket[dto.TeacherAssignmentItem]{Count: int64(len(rows)), Items: []dto.TeacherAssignmentItem{}}
	for i, r := range rows {
		if i >= limit {
			break
		}
		out.Items = append(out.Items, toTeacherAssignmentItem(r))
	}
	return out
}

// todoBadge: số trên menu = việc phải làm (gia hạn chờ duyệt + bài chờ chốt + bài quá hạn còn người chưa nộp + bài kẹt
// chấm). "Sắp tới hạn" và "chưa công bố" chỉ để xem, không tính.
func todoBadge(extensions int64, b todoBuckets) int64 {
	return extensions + int64(len(b.awaiting)+len(b.overdue)+len(b.stuck))
}

func (s *AssignmentManageService) todoRows(ctx context.Context, actorID uuid.UUID, classID *uuid.UUID, now time.Time) ([]repository.ManagedAssignmentRow, error) {
	rows, _, err := s.repo.ListManagedAssignments(ctx, actorID, now, now.Add(-todoStuckPendingAfter), judgeableLanguageNames(),
		repository.ManagedAssignmentFilter{ClassID: classID, ExcludeArchived: true})
	return rows, err
}

// Todo: trang "Việc cần làm" của người gọi (chỉ bài họ là chủ). limit: số mục tối đa mỗi nhóm (mặc định 20, tối đa 100).
func (s *AssignmentManageService) Todo(ctx context.Context, actorID uuid.UUID, classID *uuid.UUID, limit int) (*dto.TeacherTodoDTO, error) {
	limit = clampTodoLimit(limit)
	now := s.now()
	rows, err := s.todoRows(ctx, actorID, classID, now)
	if err != nil {
		return nil, err
	}
	exts, extTotal, err := s.repo.ListPendingExtensions(ctx, actorID, classID, limit)
	if err != nil {
		return nil, err
	}
	b := splitTodo(rows, now)
	out := &dto.TeacherTodoDTO{
		GeneratedAt:          now.UTC(),
		BadgeCount:           todoBadge(extTotal, b),
		PendingExtensions:    dto.TodoBucket[dto.TodoExtensionItem]{Count: extTotal, Items: []dto.TodoExtensionItem{}},
		AwaitingFinalization: todoBucketOf(b.awaiting, limit),
		OverdueMissing:       todoBucketOf(b.overdue, limit),
		DueSoon:              todoBucketOf(b.dueSoon, limit),
		StuckSubmissions:     todoBucketOf(b.stuck, limit),
		Unpublished:          todoBucketOf(b.unpublished, limit),
	}
	for _, e := range exts {
		out.PendingExtensions.Items = append(out.PendingExtensions.Items, dto.TodoExtensionItem{
			RequestID: e.ID, AssignmentID: e.AssignmentID, AssignmentName: e.Title, ClassID: e.ClassID, ClassName: e.ClassName,
			StudentID: e.StudentID, StudentName: personName(e.FullName, e.UserName), Reason: e.Reason,
			RequestedDays: e.RequestedDays, RequestedUntil: utcPtr(e.RequestedUntil), CreatedAt: e.CreatedAt.UTC(),
		})
	}
	return out, nil
}

// TodoCount: chỉ các con số (badge menu). Cùng định nghĩa với Todo.
func (s *AssignmentManageService) TodoCount(ctx context.Context, actorID uuid.UUID) (*dto.TeacherTodoCountDTO, error) {
	now := s.now()
	rows, err := s.todoRows(ctx, actorID, nil, now)
	if err != nil {
		return nil, err
	}
	_, extTotal, err := s.repo.ListPendingExtensions(ctx, actorID, nil, 1)
	if err != nil {
		return nil, err
	}
	b := splitTodo(rows, now)
	return &dto.TeacherTodoCountDTO{
		BadgeCount: todoBadge(extTotal, b), PendingExtensions: extTotal, AwaitingFinalization: int64(len(b.awaiting)),
		OverdueMissing: int64(len(b.overdue)), StuckSubmissions: int64(len(b.stuck)), DueSoon: int64(len(b.dueSoon)),
		Unpublished: int64(len(b.unpublished)),
	}, nil
}

// TeacherAssignmentQuery: bộ lọc GET /teacher/assignments (đã parse ở handler).
type TeacherAssignmentQuery struct {
	ClassID        *uuid.UUID
	Statuses       []string
	Types          []string
	Kinds          []string
	DueFrom, DueTo *time.Time
	Search         string
	Sort           string
	Page, PageSize int
}

var (
	validAssignmentStatuses = map[string]bool{"draft": true, "scheduled": true, "open": true, "past_due": true, "closed": true, "awaiting_finalization": true}
	validAssignmentTypes    = map[string]bool{"live_coding": true, "homework": true, "project": true}
	validAssignmentKinds    = map[string]bool{"code": true, "multiple_choice": true, "essay": true}
)

func checkValues(values []string, allowed map[string]bool) error {
	for _, v := range values {
		if !allowed[v] {
			return errManageInvalidFilter.WithFields(map[string]any{"value": v})
		}
	}
	return nil
}

// ListAssignments: bài người gọi là chủ, có lọc / sắp xếp / phân trang, mỗi dòng kèm tiến độ nộp và số chờ chốt.
func (s *AssignmentManageService) ListAssignments(ctx context.Context, actorID uuid.UUID, q TeacherAssignmentQuery) (*dto.TeacherAssignmentListDTO, error) {
	if err := checkValues(q.Statuses, validAssignmentStatuses); err != nil {
		return nil, err
	}
	if err := checkValues(q.Types, validAssignmentTypes); err != nil {
		return nil, err
	}
	if err := checkValues(q.Kinds, validAssignmentKinds); err != nil {
		return nil, err
	}
	if !repository.ValidManagedAssignmentSort(q.Sort) {
		return nil, errManageInvalidFilter.WithFields(map[string]any{"value": q.Sort})
	}
	if q.DueFrom != nil && q.DueTo != nil && q.DueTo.Before(*q.DueFrom) {
		return nil, errManageInvalidFilter.WithFields(map[string]any{"value": "due_to"})
	}
	f := repository.ManagedAssignmentFilter{ClassID: q.ClassID, Types: q.Types, Kinds: q.Kinds, DueFrom: q.DueFrom, DueTo: q.DueTo,
		Search: q.Search, Sort: q.Sort}
	for _, st := range q.Statuses {
		if st == "awaiting_finalization" {
			f.AwaitingOnly = true
			continue
		}
		f.Statuses = append(f.Statuses, st)
	}
	page, pageSize := normalizeManagePage(q.Page, q.PageSize)
	f.Page, f.PageSize = page, pageSize
	now := s.now()
	rows, total, err := s.repo.ListManagedAssignments(ctx, actorID, now, now.Add(-todoStuckPendingAfter), judgeableLanguageNames(), f)
	if err != nil {
		return nil, err
	}
	out := &dto.TeacherAssignmentListDTO{Items: make([]dto.TeacherAssignmentItem, 0, len(rows)), Total: total, Page: page, PageSize: pageSize}
	for _, r := range rows {
		out.Items = append(out.Items, toTeacherAssignmentItem(r))
	}
	return out, nil
}

// normalizeManagePage: page >= 1 (tối đa 10000), page_size mặc định 20, tối đa 100.
func normalizeManagePage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if page > 10000 {
		page = 10000
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return page, pageSize
}

func personName(fullName *string, userName string) string {
	if fullName != nil && strings.TrimSpace(*fullName) != "" {
		return strings.TrimSpace(*fullName)
	}
	return userName
}

// parseRFC3339: thời điểm client gửi; sai định dạng -> ERR_INVALID_TIME.
func parseRFC3339(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, errManageInvalidTime
	}
	return t, nil
}

// isKnown: err là lỗi nghiệp vụ đã biết (trả nguyên cho client).
func isKnown(err error) bool {
	var known *apperr.KnownError
	return errors.As(err, &known)
}
