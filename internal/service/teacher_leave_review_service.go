package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// TeacherLeaveReviewService — người có quyền trên lớp duyệt/từ chối đơn xin nghỉ của giảng viên (/leave-requests). Duyệt =
// đổi đơn sang approved và ghi class_sessions.substitute_teacher_id trong CÙNG transaction; mọi quyền của người dạy thay
// (lớp của tôi, điểm danh, phòng live) đã suy ra từ cột đó nên không phải cấp thêm gì.
//
// Ai được duyệt (leaveDecider): admin hệ thống; chủ lớp (người tạo lớp hoặc giảng viên chủ khoá, classOwner); giảng viên
// CHÍNH của lớp (teacher_classes.role = primary); chủ/quản trị tổ chức sở hữu lớp (orgManagesClass). Trợ giảng thì không:
// họ ngang hàng hoặc thấp hơn người xin nghỉ. Người xin nghỉ không bao giờ tự duyệt đơn của mình, kể cả khi là admin/chủ lớp.
type TeacherLeaveReviewServiceInterface interface {
	List(ctx context.Context, actorID uuid.UUID, isAdmin bool, q dto.TeacherLeaveReviewQuery) (*dto.TeacherLeaveRequestListDTO, error)
	Get(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error)
	Approve(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, req dto.ReviewTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error)
	Reject(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, note string) (*dto.TeacherLeaveRequestDTO, error)
	SubstituteCandidates(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, keyword string) ([]dto.LeaveSubstituteCandidateDTO, error)
}

// leaveSubstituteSearcher: ô chọn người dạy thay (TeacherRepository có sẵn): giảng viên đang hoạt động, orgID != nil thì chỉ
// thành viên active của tổ chức đó.
type leaveSubstituteSearcher interface {
	SearchAssignable(ctx context.Context, orgID *uuid.UUID, keyword string, limit int) ([]model.User, error)
}

type TeacherLeaveReviewService struct {
	repo       *repository.TeacherLeaveRequestRepository
	classRepo  repository.ClassRepositoryInterface
	courseRepo repository.CourseRepositoryInterface
	teachers   leaveTeacherExistence
	candidates leaveSubstituteSearcher // nil = ô chọn người dạy thay trả rỗng
	authz      ClassAuthorizer
	notifier   absenceNotifier // nil = không gửi (test)
	now        func() time.Time
}

func NewTeacherLeaveReviewService(repo *repository.TeacherLeaveRequestRepository, classRepo repository.ClassRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface, teachers leaveTeacherExistence, authz ClassAuthorizer, notifier absenceNotifier) *TeacherLeaveReviewService {
	s := &TeacherLeaveReviewService{repo: repo, classRepo: classRepo, courseRepo: courseRepo, teachers: teachers, authz: authz, notifier: notifier, now: time.Now}
	if c, ok := teachers.(leaveSubstituteSearcher); ok {
		s.candidates = c
	}
	return s
}

// Mã lỗi ổn định cho mobile/web (bổ sung cho các mã ở teacher_leave_request_service.go).
const (
	ErrTeacherLeaveSelfReviewCode       = "ERR_LEAVE_SELF_REVIEW"
	ErrTeacherLeaveForbiddenCode        = "ERR_FORBIDDEN"
	ErrTeacherLeaveSubstituteBusyCode   = "ERR_SUBSTITUTE_BUSY"
	ErrTeacherLeaveSessionHasSubstitute = "ERR_SESSION_HAS_SUBSTITUTE"
)

var (
	errLeaveSelfReview = apperr.ForbiddenCode(ErrTeacherLeaveSelfReviewCode, "Bạn không thể tự duyệt đơn xin nghỉ của chính mình.")
	errLeaveForbidden  = apperr.ForbiddenCode(ErrTeacherLeaveForbiddenCode,
		"Chỉ chủ lớp, giảng viên chính, quản trị tổ chức của lớp hoặc quản trị viên mới duyệt được đơn xin nghỉ.")
	errLeaveSessionGone         = apperr.ConflictCode(ErrSessionCancelledCode, "Buổi học đã bị huỷ hoặc xoá nên không duyệt được đơn. Hãy từ chối đơn này.")
	errLeaveOrgForbidden        = apperr.ForbiddenCode(ErrTeacherLeaveForbiddenCode, "Bạn không có quyền duyệt đơn xin nghỉ của tổ chức này.")
	errLeaveCandidatesOwnerOnly = apperr.ForbiddenCode(ErrTeacherLeaveForbiddenCode,
		"Chỉ chủ lớp hoặc quản trị viên mới tìm được người dạy thay cho lớp cá nhân. Bạn vẫn duyệt được với người giảng viên đã đề xuất.")
	errLeaveInvalidDate = apperr.BadRequestCode("ERR_VALIDATION", "Ngày lọc không hợp lệ. Dùng dạng YYYY-MM-DD, ngày bắt đầu không sau ngày kết thúc.")
)

// leaveAccess: kết quả xét quyền của actorID trên đơn của một lớp (chưa xét "tự duyệt").
//   - decide: được duyệt/từ chối ngay (vai trên lớp hoặc quyền tổ chức, và lớp không khoá phí sàn; admin luôn được).
//   - orgGranted: có ORG_LEAVE_APPROVE ở tổ chức sở hữu lớp (không xét khoá).
//   - locked: lớp đang khoá phí sàn (chỉ tính khi người gọi có vai/quyền trên lớp và không phải admin).
type leaveAccess struct{ decide, orgGranted, locked bool }

// leaveDecider: actorID có quyền quyết định đơn của lớp này không. Fail-closed: lỗi đọc là lỗi. Mỗi truy vấn chạy tối đa một lần
// (vai trên lớp, quyền tổ chức, khoá phí sàn), khoá phí sàn chỉ tra khi người gọi có vai/quyền. strictLock: đường GHI (duyệt,
// từ chối, ô chọn người dạy thay) — lỗi DB khi tra khoá phí sàn là lỗi (fail-closed), không coi như chưa khoá.
func (s *TeacherLeaveReviewService) leaveDecider(ctx context.Context, actorID uuid.UUID, isAdmin bool, class *model.Class, strictLock bool) (leaveAccess, error) {
	if isAdmin {
		return leaveAccess{decide: true}, nil
	}
	var acc leaveAccess
	roleOK, err := classOwner(ctx, s.classRepo, s.courseRepo, actorID, class)
	if err != nil {
		return acc, err
	}
	if !roleOK {
		role, err := s.classRepo.GetTeacherRole(ctx, class.ID, actorID)
		if err != nil {
			return acc, fmt.Errorf("load teacher role: %w", err)
		}
		roleOK = role == repository.TeacherRolePrimary
	}
	if acc.orgGranted, err = orgAllows(ctx, s.classRepo, s.authz, actorID, class.OrganizationID, orgLeaveApprovePerms...); err != nil {
		return acc, err
	}
	if !roleOK && !acc.orgGranted {
		return acc, nil
	}
	// Phí sàn: lớp của đối tác hết hạn khoá mọi thao tác quản lý (cùng luật ensureClassManage).
	if strictLock {
		if acc.locked, err = classPartnerLockedStrict(ctx, class.ID); err != nil {
			return acc, fmt.Errorf("check platform fee lock: %w", err)
		}
	} else {
		acc.locked = classPartnerLocked(ctx, class.ID)
	}
	acc.decide = !acc.locked
	return acc, nil
}

// strictClassLocker: cổng phí sàn báo được lỗi tra khoá (PlatformFeeLock.ClassLockedStrict).
type strictClassLocker interface {
	ClassLockedStrict(ctx context.Context, classID uuid.UUID) (bool, error)
}

// classPartnerLockedStrict: như classPartnerLocked nhưng lỗi tra khoá trả lỗi thay vì "chưa khoá" (dùng cho đường ghi). Cổng
// không hỗ trợ bản strict (test) thì dùng ClassLocked.
func classPartnerLockedStrict(ctx context.Context, classID uuid.UUID) (bool, error) {
	g := activePartnerGate(ctx)
	if g == nil {
		return false, nil
	}
	if strict, ok := g.(strictClassLocker); ok {
		return strict.ClassLockedStrict(ctx, classID)
	}
	return g.ClassLocked(ctx, classID), nil
}

// loadForDecision tải đơn và lớp, kiểm người gọi được quyết định đơn. Người không liên quan tới lớp nhận 404 (không dò được id
// đơn); người thấy được lớp mà không đủ quyền nhận 403; người xin nghỉ nhận 403 ERR_LEAVE_SELF_REVIEW.
//
// Lớp tổ chức đang khoá phí sàn: người có ORG_LEAVE_APPROVE ở tổ chức vẫn XEM được (forView, lockedView = true: vai tổ chức
// khi quá hạn chỉ còn đọc), còn duyệt/từ chối nhận 403 PLATFORM_FEE_EXPIRED (không phải 404: họ thấy đơn trong danh sách).
// forView = false là đường ghi: khoá phí sàn tra ở chế độ strict.
func (s *TeacherLeaveReviewService) loadForDecision(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, forView bool) (row *model.TeacherLeaveRequest, class *model.Class, lockedView bool, err error) {
	row, err = s.repo.FindByID(ctx, requestID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("load leave request: %w", err)
	}
	if row == nil {
		return nil, nil, false, errLeaveRequestNotFound
	}
	if row.TeacherID == actorID {
		return nil, nil, false, errLeaveSelfReview
	}
	class, err = s.classRepo.GetByID(ctx, row.Session.ClassID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("load class: %w", err)
	}
	if class == nil {
		return nil, nil, false, errLeaveRequestNotFound // lớp đã xoá: không còn ai quản lý đơn của lớp
	}
	acc, err := s.leaveDecider(ctx, actorID, isAdmin, class, !forView)
	if err != nil {
		return nil, nil, false, err
	}
	if acc.decide {
		return row, class, false, nil
	}
	if acc.orgGranted && acc.locked {
		if forView {
			return row, class, true, nil
		}
		return nil, nil, false, ErrPartnerFeeExpiredManage
	}
	related, err := s.classRepo.IsUserRelatedToClass(ctx, class.ID, actorID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("check class membership: %w", err)
	}
	if related {
		return nil, nil, false, errLeaveForbidden
	}
	return nil, nil, false, errLeaveRequestNotFound
}

// List: đơn người gọi duyệt được, lọc theo q.
//   - q.OrganizationID != nil (khu tổ chức): người gọi phải có ORG_LEAVE_APPROVE ở tổ chức đó (admin thì không cần), không thì
//     403. Liệt kê đơn của MỌI lớp thuộc tổ chức, kể cả lớp đang khoá phí sàn (chỉ xem: fee_locked = true). Không bao giờ có
//     đơn của lớp tổ chức khác hay lớp cá nhân.
//   - q.ClassID != nil: đơn của đúng lớp đó (người không duyệt được lớp nhận 404; lọc kèm tổ chức thì lớp phải thuộc tổ chức).
//   - còn lại: đơn của mọi lớp người gọi duyệt được (cùng luật leaveDecider, viết thành điều kiện SQL ở repository).
//
// Đơn của chính người gọi không bao giờ có trong danh sách.
func (s *TeacherLeaveReviewService) List(ctx context.Context, actorID uuid.UUID, isAdmin bool, q dto.TeacherLeaveReviewQuery) (*dto.TeacherLeaveRequestListDTO, error) {
	if q.Status != "" && !containsString(model.TeacherLeaveStatuses, q.Status) {
		return nil, apperr.BadRequestCode(ErrTeacherLeaveInvalidStatus, "Trạng thái lọc không hợp lệ. Dùng một trong: "+strings.Join(model.TeacherLeaveStatuses, ", ")+".")
	}
	if err := validateLeaveDateRange(q.From, q.To); err != nil {
		return nil, err
	}
	page, pageSize := absencePaging(q.Page, q.PageSize)
	f := repository.TeacherLeaveReviewFilter{ReviewerID: actorID, Status: q.Status, TeacherID: q.TeacherID, DateFrom: q.From, DateTo: q.To}
	switch {
	case q.OrganizationID != nil:
		if !isAdmin {
			ok, err := orgAllows(ctx, s.classRepo, s.authz, actorID, q.OrganizationID, orgLeaveApprovePerms...)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, errLeaveOrgForbidden
			}
		}
		f.OrganizationID = q.OrganizationID
		f.AllClasses = true
		if q.ClassID != nil {
			class, err := s.classRepo.GetByID(ctx, *q.ClassID)
			if err != nil {
				return nil, fmt.Errorf("load class: %w", err)
			}
			if class == nil || class.OrganizationID == nil || *class.OrganizationID != *q.OrganizationID {
				return nil, apperr.NotFound("Không tìm thấy lớp học.")
			}
			f.AllClasses, f.ClassIDs = false, []uuid.UUID{*q.ClassID}
		}
	case q.ClassID != nil:
		class, err := s.classRepo.GetByID(ctx, *q.ClassID)
		if err != nil {
			return nil, fmt.Errorf("load class: %w", err)
		}
		if class == nil {
			return nil, apperr.NotFound("Không tìm thấy lớp học.")
		}
		acc, err := s.leaveDecider(ctx, actorID, isAdmin, class, false)
		if err != nil {
			return nil, err
		}
		// Người có quyền tổ chức trên lớp đang khoá phí sàn vẫn xem được (đơn mang fee_locked), như GET một đơn.
		if !acc.decide && !(acc.orgGranted && acc.locked) {
			return nil, apperr.NotFound("Không tìm thấy lớp học.")
		}
		f.ClassIDs = []uuid.UUID{*q.ClassID}
	case isAdmin:
		f.AllClasses = true
	default:
		ids, err := s.reviewableClassIDs(ctx, actorID, q.Status)
		if err != nil {
			return nil, err
		}
		f.ClassIDs = ids
	}
	rows, total, err := s.repo.ListForReview(ctx, f, page, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list leave requests for review: %w", err)
	}
	items := make([]dto.TeacherLeaveRequestDTO, len(rows))
	classIDs := make([]uuid.UUID, 0, len(rows))
	for i := range rows {
		items[i] = toTeacherLeaveRequestDTO(&rows[i])
		classIDs = append(classIDs, items[i].ClassID)
	}
	if !isAdmin && len(classIDs) > 0 {
		locked := classesPartnerLocked(ctx, classIDs)
		for i := range items {
			items[i].FeeLocked = locked[items[i].ClassID]
		}
	}
	return &dto.TeacherLeaveRequestListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// validateLeaveDateRange: from/to rỗng hoặc YYYY-MM-DD, from không sau to.
func validateLeaveDateRange(from, to string) error {
	var fromT, toT time.Time
	var err error
	if from != "" {
		if fromT, err = time.Parse("2006-01-02", from); err != nil {
			return errLeaveInvalidDate
		}
	}
	if to != "" {
		if toT, err = time.Parse("2006-01-02", to); err != nil {
			return errLeaveInvalidDate
		}
	}
	if from != "" && to != "" && fromT.After(toT) {
		return errLeaveInvalidDate
	}
	return nil
}

// reviewableClassIDs: lớp có đơn mà actorID (không phải admin) duyệt được — ĐÚNG luật leaveDecider: phần vai trên lớp lọc bằng
// SQL (ReviewCandidateClassIDs), rồi bỏ lớp đang khoá phí sàn (leaveDecider từ chối người không phải admin trên lớp đó). Nhờ
// vậy danh sách không bao giờ hiện đơn mà GET/duyệt trả 404/403. Lớp đã lưu trữ VẪN hiện: vẫn xem và từ chối được (chỉ duyệt bị 409).
func (s *TeacherLeaveReviewService) reviewableClassIDs(ctx context.Context, actorID uuid.UUID, status string) ([]uuid.UUID, error) {
	managed, err := managedOrgIDsOf(ctx, s.classRepo, s.authz, actorID, nil, orgLeaveApprovePerms...)
	if err != nil {
		return nil, fmt.Errorf("load managed organizations: %w", err)
	}
	candidates, err := s.repo.ReviewCandidateClassIDs(ctx, actorID, managed, status)
	if err != nil {
		return nil, fmt.Errorf("load reviewable classes: %w", err)
	}
	locked := classesPartnerLocked(ctx, candidates)
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, id := range candidates {
		if !locked[id] {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *TeacherLeaveReviewService) Get(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	row, _, lockedView, err := s.loadForDecision(ctx, actorID, isAdmin, requestID, true)
	if err != nil {
		return nil, err
	}
	out := toTeacherLeaveRequestDTO(row)
	out.FeeLocked = lockedView
	return &out, nil
}

// Approve duyệt đơn. Người dạy thay = req.SubstituteTeacherID nếu có (người duyệt chọn/đổi), không thì người giảng viên đã
// đề xuất; có thể không có ai (duyệt nghỉ mà không giao buổi cho người khác, buổi giữ nguyên các giảng viên còn lại).
//
// Thứ tự: quyền -> lớp chưa lưu trữ -> người dạy thay hợp lệ (đọc, ngoài transaction, để báo lỗi sớm) -> transaction: khoá theo
// người dạy thay, kiểm lại lớp chưa lưu trữ và người dạy thay hợp lệ dưới khoá FOR SHARE, khoá dòng buổi, kiểm buổi còn dạy được/không trùng lịch/không đè người dạy thay khác, gán người dạy thay, rồi đổi đơn có điều kiện
// status = pending. Bất kỳ bước nào trong transaction thất bại thì buổi cũng không bị đổi.
func (s *TeacherLeaveReviewService) Approve(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, req dto.ReviewTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error) {
	row, class, _, err := s.loadForDecision(ctx, actorID, isAdmin, requestID, false)
	if err != nil {
		return nil, err
	}
	if row.Status != model.TeacherLeavePending {
		return nil, errLeaveNotPending
	}
	if class.Status == classStatusArchived {
		return nil, classAccessErr(ErrClassArchived)
	}
	chosen := row.SubstituteTeacherID
	if req.SubstituteTeacherID != nil && strings.TrimSpace(*req.SubstituteTeacherID) != "" {
		id, err := uuid.Parse(strings.TrimSpace(*req.SubstituteTeacherID))
		if err != nil {
			return nil, apperr.BadRequestCode("ERR_INVALID_ID", "ID người dạy thay không hợp lệ.")
		}
		chosen = &id
	}
	if chosen != nil {
		if err := validateLeaveSubstitute(ctx, s.teachers, s.classRepo, class, row.TeacherID, *chosen); err != nil {
			return nil, err
		}
	}
	notePtr := trimmedNote(req.Note)
	now := s.now()
	substituteChanged := false
	err = s.repo.Transaction(ctx, func(tx *repository.TeacherLeaveRequestRepository) error {
		if chosen != nil {
			if err := tx.LockSubstitute(ctx, *chosen); err != nil {
				return err
			}
		}
		sess, err := tx.LockSession(ctx, row.SessionID)
		if err != nil {
			return err
		}
		if sess == nil || sess.Status == model.SessionCancelled {
			return errLeaveSessionGone
		}
		// Kiểm lại trong transaction, dưới khoá, những gì đã kiểm ở trên (lớp lưu trữ, người dạy thay hợp lệ): giữa lúc đọc và
		// lúc ghi, lớp có thể vừa bị lưu trữ hoặc người dạy thay vừa bị thu hồi vai/rời tổ chức. Khoá FOR SHARE bắt các thao
		// tác đó chờ transaction này xong. Khoá buổi trước, lớp sau (luồng ghi buổi cũng khoá dòng buổi trước) để giảm khả
		// năng chờ vòng tròn; nếu Postgres vẫn phát hiện deadlock thì transaction này bị huỷ nguyên vẹn, không ghi dở.
		classStatus, found, err := tx.ClassStatusForShare(ctx, class.ID)
		if err != nil {
			return err
		}
		if !found {
			return errLeaveRequestNotFound
		}
		if classStatus == classStatusArchived {
			return classAccessErr(ErrClassArchived)
		}
		if chosen != nil {
			isTeacher, isMember, err := tx.SubstituteEligibleForShare(ctx, *chosen, class.OrganizationID)
			if err != nil {
				return err
			}
			if !isTeacher {
				return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là một giảng viên.")
			}
			if !isMember {
				return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là thành viên của tổ chức sở hữu lớp.")
			}
		}
		if effectiveSessionStatus(sess, now) == model.SessionCompleted {
			return apperr.ConflictCode(ErrTeacherLeaveSessionEndedCode, "Buổi học đã kết thúc, không duyệt được đơn xin nghỉ. Hãy từ chối đơn này.")
		}
		current := sess.SubstituteTeacherID
		currentIsRequester := current != nil && *current == row.TeacherID
		switch {
		case chosen != nil:
			// Buổi đã có người khác dạy thay (không phải người xin nghỉ, không phải người được chọn): không lặng lẽ đè lên.
			if current != nil && !currentIsRequester && *current != *chosen {
				return apperr.ConflictCode(ErrTeacherLeaveSessionHasSubstitute, "Buổi học này đã có người khác dạy thay. Hãy đổi người dạy thay của buổi trước.")
			}
			busy, err := tx.SubstituteBusy(ctx, *chosen, sess.ID, sess.Date, sess.StartTime, sess.EndTime)
			if err != nil {
				return err
			}
			if busy {
				return apperr.ConflictCode(ErrTeacherLeaveSubstituteBusyCode, "Người dạy thay đã có buổi dạy khác trùng giờ với buổi này.")
			}
			if current == nil || *current != *chosen {
				if err := tx.SetSessionSubstitute(ctx, sess.ID, chosen, now); err != nil {
					return err
				}
				substituteChanged = true
			}
		case currentIsRequester:
			// Người xin nghỉ chính là người dạy thay của buổi và không ai thay họ: gỡ họ khỏi buổi, buổi về giảng viên của lớp.
			if err := tx.SetSessionSubstitute(ctx, sess.ID, nil, now); err != nil {
				return err
			}
		}
		ok, err := tx.ReviewPending(ctx, row.ID, model.TeacherLeaveApproved, actorID, notePtr, true, chosen, now)
		if err != nil {
			return err
		}
		if !ok {
			return errLeaveNotPending // đã bị rút hoặc người khác vừa duyệt: rollback cả việc gán người dạy thay
		}
		return nil
	})
	if err != nil {
		return nil, leaveTxErr("approve", err)
	}
	out, err := s.reload(ctx, requestID)
	if err != nil {
		return nil, err
	}
	s.notifyDecision(out, true)
	if substituteChanged {
		s.notifyClassOfSubstitute(ctx, out)
	}
	return out, nil
}

// Reject từ chối đơn, bắt buộc có lý do. Được cả khi lớp đã lưu trữ hoặc buổi đã huỷ/kết thúc: chỉ đóng đơn, không ghi gì vào lớp.
func (s *TeacherLeaveReviewService) Reject(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, note string) (*dto.TeacherLeaveRequestDTO, error) {
	row, _, _, err := s.loadForDecision(ctx, actorID, isAdmin, requestID, false)
	if err != nil {
		return nil, err
	}
	notePtr := trimmedNote(note)
	if notePtr == nil {
		return nil, apperr.BadRequestCode("ERR_VALIDATION", "Vui lòng nhập lý do từ chối.")
	}
	ok, err := s.repo.ReviewPending(ctx, row.ID, model.TeacherLeaveRejected, actorID, notePtr, false, nil, s.now())
	if err != nil {
		return nil, fmt.Errorf("reject leave request: %w", err)
	}
	if !ok {
		return nil, errLeaveNotPending
	}
	out, err := s.reload(ctx, requestID)
	if err != nil {
		return nil, err
	}
	s.notifyDecision(out, false)
	return out, nil
}

// maxLeaveSubstituteCandidates: trần số dòng của ô chọn người dạy thay.
const maxLeaveSubstituteCandidates = 20

// SubstituteCandidates: ô chọn người dạy thay khi duyệt một đơn. Chỉ người quyết định được đơn (cùng luật Approve, lớp khoá phí
// sàn 403, tra khoá fail-closed) mới gọi được.
//   - Lớp tổ chức: giảng viên đang hoạt động là thành viên active của tổ chức sở hữu lớp (cùng điều kiện validateLeaveSubstitute).
//   - Lớp cá nhân: chỉ chủ lớp (người tạo lớp / giảng viên chủ khoá) hoặc admin, như ô gán giảng viên của lớp (ensureOwner);
//     giảng viên chính không phải chủ lớp nhận 403. Ứng viên giới hạn ở giảng viên đã gắn với lớp/khoá hoặc cùng tổ chức với người
//     gọi (PersonalSubstituteCandidates), không lộ danh sách giảng viên toàn nền tảng.
//
// Luôn trừ người xin nghỉ. busy = đang có buổi khác trùng giờ với buổi trong đơn (duyệt với người đó sẽ 409
// ERR_SUBSTITUTE_BUSY), tính bằng MỘT truy vấn cho cả tập trả về.
func (s *TeacherLeaveReviewService) SubstituteCandidates(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, keyword string) ([]dto.LeaveSubstituteCandidateDTO, error) {
	row, class, _, err := s.loadForDecision(ctx, actorID, isAdmin, requestID, false)
	if err != nil {
		return nil, err
	}
	keyword = strings.TrimSpace(keyword)
	var users []model.User
	if class.OrganizationID != nil {
		if s.candidates == nil {
			return []dto.LeaveSubstituteCandidateDTO{}, nil
		}
		users, err = s.candidates.SearchAssignable(ctx, class.OrganizationID, keyword, maxLeaveSubstituteCandidates+1)
	} else {
		if !isAdmin {
			owner, err := classOwner(ctx, s.classRepo, s.courseRepo, actorID, class)
			if err != nil {
				return nil, err
			}
			if !owner {
				return nil, errLeaveCandidatesOwnerOnly
			}
		}
		users, err = s.repo.PersonalSubstituteCandidates(ctx, class.ID, actorID, keyword, maxLeaveSubstituteCandidates+1)
	}
	if err != nil {
		return nil, fmt.Errorf("search substitute candidates: %w", err)
	}
	picked := make([]model.User, 0, len(users))
	ids := make([]uuid.UUID, 0, len(users))
	for _, u := range users {
		if u.ID == row.TeacherID || len(picked) == maxLeaveSubstituteCandidates {
			continue
		}
		picked = append(picked, u)
		ids = append(ids, u.ID)
	}
	sess := row.Session
	busy, err := s.repo.SubstituteBusyMany(ctx, ids, sess.ID, sess.Date, sess.StartTime, sess.EndTime)
	if err != nil {
		return nil, fmt.Errorf("check substitute schedule: %w", err)
	}
	out := make([]dto.LeaveSubstituteCandidateDTO, len(picked))
	for i, u := range picked {
		out[i] = dto.LeaveSubstituteCandidateDTO{ID: u.ID, UserName: u.UserName, FullName: u.FullName, AvatarURL: u.AvatarURL, Busy: busy[u.ID]}
	}
	return out, nil
}

func (s *TeacherLeaveReviewService) reload(ctx context.Context, id uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	row, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load leave request: %w", err)
	}
	if row == nil {
		return nil, errLeaveRequestNotFound
	}
	out := toTeacherLeaveRequestDTO(row)
	return &out, nil
}

func trimmedNote(note string) *string {
	if n := strings.TrimSpace(note); n != "" {
		return &n
	}
	return nil
}

// leaveTxErr: lỗi nghiệp vụ (KnownError) đi nguyên ra handler; lỗi hạ tầng được bọc để log.
func leaveTxErr(op string, err error) error {
	var known *apperr.KnownError
	if errors.As(err, &known) {
		return err
	}
	return fmt.Errorf("%s leave request: %w", op, err)
}
