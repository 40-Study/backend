package service

// assignment_manage_service.go: quản lý bài tập của giảng viên — trang "Việc cần làm", danh sách bài có lọc, thống kê một
// bài, danh sách học viên của bài (tab Bài nộp / Chưa nộp), nhắc nộp, chốt điểm hàng loạt, gia hạn / đóng / nhân bản,
// chấm lại khi đổi test case, gia hạn từng học viên, báo phụ huynh khi quá hạn.
//
// Quyền (một định nghĩa với phần còn lại của bài tập):
//   - Phạm vi "Việc cần làm" và danh sách (mặc định): chỉ bài người gọi là CHỦ (AssignmentRepository.CanManage: host phiên
//     live, giảng viên lớp, giảng viên chủ khoá). scope=org (tuỳ chọn): mọi bài của lớp thuộc tổ chức đang chọn trong token,
//     chỉ khi người gọi có ORG_CLASSES_VIEW / ORG_CLASSES_MANAGE / ORG_ASSIGNMENTS_MANAGE ở tổ chức đó (org role, kiểm lại
//     trong DB qua org_access.go); số đếm trả ở org_badge_count, không cộng vào badge cá nhân.
//   - Thao tác GHI trên một bài (nhắc, gia hạn, đóng/mở, nhân bản, chấm lại, duyệt gia hạn, chốt điểm, cho 0 điểm; và qua
//     AuthorizeEdit cả nhóm sửa bài: PUT/DELETE /assignments/:id, công bố/huỷ công bố, thêm/import/sửa/xoá test case):
//     CanManage, admin, hoặc người có ORG_ASSIGNMENTS_MANAGE ở tổ chức của lớp (GD0 B0b; ORG_OWNER có mọi quyền tổ chức
//     nên vẫn sửa được mọi thứ trong tổ chức như quyết định PO 04/12).
//   - ĐỌC số liệu một bài (thống kê, danh sách học viên, lịch sử nhắc, danh sách gia hạn): như trên, hoặc người có
//     ORG_CLASSES_VIEW / ORG_CLASSES_MANAGE / ORG_ASSIGNMENTS_MANAGE ở tổ chức của lớp — cùng luật đọc bài nộp để chấm (R4).
//   - Người xem được bài (học viên) mà không có quyền: 403; không xem được (hoặc bài không tồn tại): 404, không dò được id.
//   - Chốt điểm / cho 0 điểm: thêm quyền chấm sổ điểm lớp (GradeService, khoá lớp, lớp chưa chốt tổng kết).

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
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
	cache       *redis.Client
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

// authorizeWrite: quyền GHI trên một bài: CanManage, admin, hoặc ORG_ASSIGNMENTS_MANAGE ở tổ chức của lớp của bài. Quyền đến
// từ vai tổ chức thì còn theo khoá phí sàn như classAccessAsAdmin: kiểm quyền trước (404/403), lớp của đối tác hết hạn -> 403
// PLATFORM_FEE_EXPIRED.
func (s *AssignmentManageService) authorizeWrite(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*model.Assignment, error) {
	ok, err := s.assignments.CanManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	locked := false
	if !ok {
		if ok, locked, err = s.orgGrantOnAssignment(ctx, assignmentID, actorID, orgAssignmentWritePerms...); err != nil {
			return nil, err
		}
	}
	a, err := s.loadAuthorized(ctx, assignmentID, actorID, isAdmin, ok)
	if err != nil {
		return nil, err
	}
	if locked {
		return nil, ErrPartnerFeeExpiredManage
	}
	return a, nil
}

// AuthorizeEdit: quyền SỬA bài của nhóm route /assignments/:id (PUT, xoá, công bố/huỷ công bố, thêm/import/sửa/xoá test
// case) — cùng luật authorizeWrite (quyết định PO 04/12: chủ tổ chức sửa được mọi thứ trong tổ chức). Không có quyền mà
// xem được bài: 403 ERR_FORBIDDEN; không xem được: 404; vai chủ tổ chức trên lớp đối tác hết hạn: 403 PLATFORM_FEE_EXPIRED.
func (s *AssignmentManageService) AuthorizeEdit(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) error {
	_, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
	return err
}

// canWrite: người gọi có qua authorizeWrite không — gọi đúng authorizeWrite một lần, không lặp luật. Dùng khi người gọi
// đã qua quyền đọc nên không bao giờ làm hỏng lần đọc: bị từ chối (403 ERR_FORBIDDEN / 404) hay vai chủ tổ chức vướng khoá
// phí sàn (403 PLATFORM_FEE_EXPIRED) -> false; lỗi khác (DB...) ghi log kèm id bài rồi cũng false.
func (s *AssignmentManageService) canWrite(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) bool {
	_, err := s.authorizeWrite(ctx, assignmentID, actorID, isAdmin)
	switch {
	case err == nil:
		return true
	case errors.Is(err, errManageAssignmentDenied), errors.Is(err, errManageAssignmentNotFound), errors.Is(err, ErrPartnerFeeExpiredManage):
		return false
	}
	log.Printf("[assignment-manage] kiểm quyền ghi bài %s: %v", assignmentID, err)
	return false
}

// orgGrantOnAssignment: quyền tổ chức perms trên lớp của bài (org_access.go: org role active của tổ chức sở hữu lớp, tổ chức
// còn sống). locked = lớp đang khoá phí sàn (chỉ khi granted). Bài không gắn lớp / không có bộ kiểm tổ chức: không có quyền.
func (s *AssignmentManageService) orgGrantOnAssignment(ctx context.Context, assignmentID, actorID uuid.UUID, perms ...string) (granted, locked bool, err error) {
	access := s.orgAccess()
	if access == nil {
		return false, false, nil
	}
	classID, err := s.repo.AssignmentClassID(ctx, assignmentID)
	if err != nil || classID == nil {
		return false, false, err
	}
	return access.OrgClassGrant(ctx, *classID, actorID, perms...)
}

// orgAccess: bộ kiểm quyền tổ chức dùng chung với AssignmentService (nil = không ai được nâng quyền qua tổ chức).
func (s *AssignmentManageService) orgAccess() assignmentOrgAccess {
	if s.assignments == nil {
		return nil
	}
	return s.assignments.orgAccess
}

// authorizeRead: CanManage / admin, hoặc quyền đọc bài tập của tổ chức sở hữu lớp (orgAssignmentReadPerms). Đọc qua vai tổ
// chức theo cùng khoá phí sàn như authorizeWrite.
func (s *AssignmentManageService) authorizeRead(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) (*model.Assignment, error) {
	ok, err := s.assignments.CanManage(ctx, assignmentID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	locked := false
	if !ok {
		if ok, locked, err = s.orgGrantOnAssignment(ctx, assignmentID, actorID, orgAssignmentReadPerms...); err != nil {
			return nil, err
		}
	}
	a, err := s.loadAuthorized(ctx, assignmentID, actorID, isAdmin, ok)
	if err != nil {
		return nil, err
	}
	if locked {
		return nil, ErrPartnerFeeExpiredManage
	}
	return a, nil
}

// loadAuthorized: allowed=false -> xem được bài mà không có quyền: 403; không xem được (kể cả lớp đang khoá phí sàn): 404.
func (s *AssignmentManageService) loadAuthorized(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin, allowed bool) (*model.Assignment, error) {
	if !allowed {
		view, err := s.assignments.CanView(ctx, assignmentID, actorID, isAdmin)
		// Lớp của bài đang khoá phí sàn: CanView trả ErrPartnerLocked trước khi xét người xem. Người gọi ở đây không có quyền
		// quản lý / quyền tổ chức trên bài nên trả 404 như bài không xem được — không lộ bài tồn tại (và đang khoá).
		if errors.Is(err, ErrPartnerLocked) {
			return nil, errManageAssignmentNotFound
		}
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

// zeroGradeAllowedForRow: zeroGradeBlocked trên các cột luật hạn nộp của dòng gộp (không truy vấn thêm).
func zeroGradeAllowedForRow(r repository.ManagedAssignmentRow, now time.Time) bool {
	a := model.Assignment{
		IsPublished: r.IsPublished, EndTime: r.EndTime, ClosedAt: r.ClosedAt, GracePeriodMinutes: r.GracePeriodMinutes,
		AllowLateSubmission: r.AllowLateSubmission, MaxLateDays: r.MaxLateDays,
	}
	return zeroGradeBlocked(&a, now) == nil
}

func toTeacherAssignmentItem(r repository.ManagedAssignmentRow, now time.Time) dto.TeacherAssignmentItem {
	notSubmitted := r.StudentCount - r.SubmittedCount
	if notSubmitted < 0 {
		notSubmitted = 0
	}
	var maxLateDays *int
	if r.MaxLateDays > 0 {
		d := r.MaxLateDays
		maxLateDays = &d
	}
	return dto.TeacherAssignmentItem{
		TeacherAssignmentRef: dto.TeacherAssignmentRef{
			ID: r.ID, Title: r.Title, Type: r.Type, Kind: r.Kind, Status: r.Status, ClassID: r.ClassID, ClassName: r.ClassName,
			SessionID: r.SessionID, StartTime: utcPtr(r.StartTime), EndTime: utcPtr(r.EndTime), ClosedAt: utcPtr(r.ClosedAt),
		},
		IsPublished: r.IsPublished, CreatedAt: r.CreatedAt.UTC(),
		AllowLateSubmission: r.AllowLateSubmission, MaxLateDays: maxLateDays, GracePeriodMinutes: r.GracePeriodMinutes,
		ZeroGradeAllowed: zeroGradeAllowedForRow(r, now),
		CanWrite:         r.CanWrite,
		StudentCount:     r.StudentCount, SubmittedCount: r.SubmittedCount, NotSubmittedCount: notSubmitted,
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

// overdueAt: thời điểm bài hết nhận bài: đóng sớm (closed_at đã qua) hoặc end_time + ân hạn đã qua (sớm hơn trong hai); nil
// khi bài vẫn đang nhận bài.
func overdueAt(r repository.ManagedAssignmentRow, now time.Time) *time.Time {
	var at *time.Time
	if r.ClosedAt != nil && !r.ClosedAt.After(now) {
		t := *r.ClosedAt
		at = &t
	}
	if r.EndTime != nil {
		due := r.EndTime.Add(time.Duration(max(r.GracePeriodMinutes, 0)) * time.Minute)
		if due.Before(now) && (at == nil || due.Before(*at)) {
			at = &due
		}
	}
	return at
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
		if at := overdueAt(r, now); at != nil && at.After(now.Add(-todoOverdueLookback)) && r.UnresolvedMissingCount > 0 {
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
	sort.SliceStable(b.overdue, func(i, j int) bool { return overdueAt(b.overdue[i], now).After(*overdueAt(b.overdue[j], now)) })
	sort.SliceStable(b.dueSoon, func(i, j int) bool { return b.dueSoon[i].EndTime.Before(*b.dueSoon[j].EndTime) })
	sort.SliceStable(b.stuck, func(i, j int) bool {
		return b.stuck[i].StuckPendingCount+b.stuck[i].JudgeErrorCount > b.stuck[j].StuckPendingCount+b.stuck[j].JudgeErrorCount
	})
	sort.SliceStable(b.unpublished, func(i, j int) bool { return b.unpublished[i].CreatedAt.After(b.unpublished[j].CreatedAt) })
	return b
}

func todoBucketOf(rows []repository.ManagedAssignmentRow, limit int, now time.Time) dto.TodoBucket[dto.TeacherAssignmentItem] {
	out := dto.TodoBucket[dto.TeacherAssignmentItem]{Count: int64(len(rows)), Items: []dto.TeacherAssignmentItem{}}
	for i, r := range rows {
		if i >= limit {
			break
		}
		out.Items = append(out.Items, toTeacherAssignmentItem(r, now))
	}
	return out
}

// todoBadge: số trên menu = việc phải làm (gia hạn chờ duyệt + bài chờ chốt + bài quá hạn còn người chưa nộp + bài kẹt
// chấm). "Sắp tới hạn" và "chưa công bố" chỉ để xem, không tính.
func todoBadge(extensions int64, b todoBuckets) int64 {
	return extensions + int64(len(b.awaiting)+len(b.overdue)+len(b.stuck))
}

// todoScanWindow: trang việc cần làm chỉ quét bài hạn trong 30 ngày gần nhất, chưa có hạn, chưa công bố, hoặc còn bài nộp
// chưa chốt / gia hạn chờ duyệt (repository.ManagedAssignmentFilter.TodoSince).
const todoScanWindow = 30 * 24 * time.Hour

// ManageScope: phạm vi trang việc cần làm / danh sách. OrgID nil = bài của chính người gọi; khác nil = mọi bài của tổ chức
// (chỉ dựng qua ResolveOrgScope).
type ManageScope struct {
	OrgID *uuid.UUID
	// CanWrite: phạm vi tổ chức — người gọi có ORG_ASSIGNMENTS_MANAGE ở tổ chức OrgID (ghi được mọi bài của tổ chức).
	CanWrite bool
}

var errOrgScopeDenied = apperr.ForbiddenCode("ERR_FORBIDDEN", "scope=org chỉ dành cho người quản lý lớp / bài tập của tổ chức đang chọn.")

// ResolveOrgScope: scope=org hợp lệ khi token có tổ chức đang chọn và người gọi có quyền đọc bài tập của tổ chức đó
// (orgAssignmentReadPerms qua org role, kiểm trong DB, không tin claim vai): active_org_id giả / không còn quyền -> 403.
// CanWrite = có ORG_ASSIGNMENTS_MANAGE ở tổ chức đó (can_write của từng dòng, khớp authorizeWrite).
func (s *AssignmentManageService) ResolveOrgScope(ctx context.Context, actorID uuid.UUID, activeOrgID *uuid.UUID) (ManageScope, error) {
	access := s.orgAccess()
	if activeOrgID == nil || *activeOrgID == uuid.Nil || access == nil {
		return ManageScope{}, errOrgScopeDenied
	}
	ok, err := access.OrgAllows(ctx, *activeOrgID, actorID, orgAssignmentReadPerms...)
	if err != nil {
		return ManageScope{}, err
	}
	if !ok {
		return ManageScope{}, errOrgScopeDenied
	}
	canWrite, err := access.OrgAllows(ctx, *activeOrgID, actorID, orgAssignmentWritePerms...)
	if err != nil {
		return ManageScope{}, err
	}
	// Phí sàn: tổ chức hết hạn thì mọi lớp của tổ chức bị khoá với chủ tổ chức (như middleware PlatformFeeLock và
	// classAccessAsAdmin), nên cả danh sách scope=org trả 403 PLATFORM_FEE_EXPIRED thay vì liệt kê lớp bị khoá.
	if orgPartnerLocked(ctx, *activeOrgID) {
		return ManageScope{}, ErrPartnerFeeExpiredManage
	}
	org := *activeOrgID
	return ManageScope{OrgID: &org, CanWrite: canWrite}, nil
}

func (s *AssignmentManageService) todoRows(ctx context.Context, actorID uuid.UUID, scope ManageScope, classID *uuid.UUID, now time.Time) ([]repository.ManagedAssignmentRow, error) {
	since := now.Add(-todoScanWindow)
	rows, _, err := s.repo.ListManagedAssignments(ctx, actorID, now, now.Add(-todoStuckPendingAfter), judgeableLanguageNames(),
		repository.ManagedAssignmentFilter{ClassID: classID, OrgID: scope.OrgID, OrgCanWrite: scope.CanWrite, ExcludeArchived: true, TodoSince: &since})
	return rows, err
}

func scopeName(scope ManageScope) string {
	if scope.OrgID != nil {
		return "org"
	}
	return "me"
}

// Todo: trang "Việc cần làm". limit: số mục tối đa mỗi nhóm (mặc định 20, tối đa 100). scope=org: badge_count = 0, số đếm ở
// org_badge_count.
func (s *AssignmentManageService) Todo(ctx context.Context, actorID uuid.UUID, scope ManageScope, classID *uuid.UUID, limit int) (*dto.TeacherTodoDTO, error) {
	limit = clampTodoLimit(limit)
	now := s.now()
	rows, err := s.todoRows(ctx, actorID, scope, classID, now)
	if err != nil {
		return nil, err
	}
	exts, extTotal, err := s.repo.ListPendingExtensions(ctx, actorID, classID, scope.OrgID, limit)
	if err != nil {
		return nil, err
	}
	b := splitTodo(rows, now)
	out := &dto.TeacherTodoDTO{
		GeneratedAt:          now.UTC(),
		Scope:                scopeName(scope),
		PendingExtensions:    dto.TodoBucket[dto.TodoExtensionItem]{Count: extTotal, Items: []dto.TodoExtensionItem{}},
		AwaitingFinalization: todoBucketOf(b.awaiting, limit, now),
		OverdueMissing:       todoBucketOf(b.overdue, limit, now),
		DueSoon:              todoBucketOf(b.dueSoon, limit, now),
		StuckSubmissions:     todoBucketOf(b.stuck, limit, now),
		Unpublished:          todoBucketOf(b.unpublished, limit, now),
	}
	if badge := todoBadge(extTotal, b); scope.OrgID != nil {
		out.OrgBadgeCount = &badge
	} else {
		out.BadgeCount = badge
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

// todoCountCacheTTL: /todo/count được cache theo người gọi + phạm vi 30 giây (không chủ động xoá cache khi dữ liệu đổi).
const todoCountCacheTTL = 30 * time.Second

// TodoCount: chỉ các con số (badge menu). Cùng định nghĩa với Todo.
func (s *AssignmentManageService) TodoCount(ctx context.Context, actorID uuid.UUID, scope ManageScope) (*dto.TeacherTodoCountDTO, error) {
	key := "assignment_todo_count:" + scopeName(scope) + ":" + actorID.String()
	if scope.OrgID != nil {
		key += ":" + scope.OrgID.String()
	}
	if s.cache != nil {
		if raw, err := s.cache.Get(ctx, key).Bytes(); err == nil {
			var cached dto.TeacherTodoCountDTO
			if json.Unmarshal(raw, &cached) == nil {
				return &cached, nil
			}
		}
	}
	now := s.now()
	rows, err := s.todoRows(ctx, actorID, scope, nil, now)
	if err != nil {
		return nil, err
	}
	_, extTotal, err := s.repo.ListPendingExtensions(ctx, actorID, nil, scope.OrgID, 1)
	if err != nil {
		return nil, err
	}
	b := splitTodo(rows, now)
	out := &dto.TeacherTodoCountDTO{
		Scope: scopeName(scope), PendingExtensions: extTotal, AwaitingFinalization: int64(len(b.awaiting)),
		OverdueMissing: int64(len(b.overdue)), StuckSubmissions: int64(len(b.stuck)), DueSoon: int64(len(b.dueSoon)),
		Unpublished: int64(len(b.unpublished)),
	}
	if badge := todoBadge(extTotal, b); scope.OrgID != nil {
		out.OrgBadgeCount = &badge
	} else {
		out.BadgeCount = badge
	}
	if s.cache != nil {
		if raw, err := json.Marshal(out); err == nil {
			_ = s.cache.Set(ctx, key, raw, todoCountCacheTTL).Err()
		}
	}
	return out, nil
}

// SetCache: Redis cho cache /todo/count (nil = không cache).
func (s *AssignmentManageService) SetCache(rdb *redis.Client) { s.cache = rdb }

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
	Scope          ManageScope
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
	f := repository.ManagedAssignmentFilter{ClassID: q.ClassID, OrgID: q.Scope.OrgID, OrgCanWrite: q.Scope.CanWrite, Types: q.Types, Kinds: q.Kinds, DueFrom: q.DueFrom, DueTo: q.DueTo,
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
		out.Items = append(out.Items, toTeacherAssignmentItem(r, now))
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

// orgLockChecker: cổng phí sàn trả lời khoá theo CHỦ đăng ký (PlatformFeeLock có). Cổng không có = không khoá.
type orgLockChecker interface {
	OwnerLocked(ctx context.Context, ownerType string, ownerID uuid.UUID) (bool, *time.Time)
}

// orgPartnerLocked: tổ chức đang hết hạn phí sàn.
func orgPartnerLocked(ctx context.Context, orgID uuid.UUID) bool {
	if c, ok := activePartnerGate(ctx).(orgLockChecker); ok {
		locked, _ := c.OwnerLocked(ctx, model.PlatformFeeTargetOrg, orgID)
		return locked
	}
	return false
}
