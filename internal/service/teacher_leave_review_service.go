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
	List(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID *uuid.UUID, status string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error)
	Get(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error)
	Approve(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, req dto.ReviewTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error)
	Reject(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, note string) (*dto.TeacherLeaveRequestDTO, error)
}

type TeacherLeaveReviewService struct {
	repo       *repository.TeacherLeaveRequestRepository
	classRepo  repository.ClassRepositoryInterface
	courseRepo repository.CourseRepositoryInterface
	teachers   leaveTeacherExistence
	authz      ClassAuthorizer
	notifier   absenceNotifier // nil = không gửi (test)
	now        func() time.Time
}

func NewTeacherLeaveReviewService(repo *repository.TeacherLeaveRequestRepository, classRepo repository.ClassRepositoryInterface,
	courseRepo repository.CourseRepositoryInterface, teachers leaveTeacherExistence, authz ClassAuthorizer, notifier absenceNotifier) *TeacherLeaveReviewService {
	return &TeacherLeaveReviewService{repo: repo, classRepo: classRepo, courseRepo: courseRepo, teachers: teachers, authz: authz, notifier: notifier, now: time.Now}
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
	errLeaveSessionGone = apperr.ConflictCode(ErrSessionCancelledCode, "Buổi học đã bị huỷ hoặc xoá nên không duyệt được đơn. Hãy từ chối đơn này.")
)

// leaveDecider: actorID có quyền quyết định đơn của lớp này không (chưa xét "tự duyệt"). Fail-closed: lỗi đọc là lỗi.
func (s *TeacherLeaveReviewService) leaveDecider(ctx context.Context, actorID uuid.UUID, isAdmin bool, class *model.Class) (bool, error) {
	if isAdmin {
		return true, nil
	}
	// Phí sàn: lớp của đối tác hết hạn khoá mọi thao tác quản lý (cùng luật ensureClassManage).
	if classPartnerLocked(ctx, class.ID) {
		return false, nil
	}
	if owner, err := classOwner(ctx, s.courseRepo, actorID, class); err != nil || owner {
		return owner, err
	}
	role, err := s.classRepo.GetTeacherRole(ctx, class.ID, actorID)
	if err != nil {
		return false, fmt.Errorf("load teacher role: %w", err)
	}
	if role == repository.TeacherRolePrimary {
		return true, nil
	}
	return orgManagesClass(ctx, s.classRepo, s.authz, actorID, class)
}

// loadForDecision tải đơn và lớp, kiểm người gọi được quyết định đơn. Người không liên quan tới lớp nhận 404 (không dò được id
// đơn); người thấy được lớp mà không đủ quyền nhận 403; người xin nghỉ nhận 403 ERR_LEAVE_SELF_REVIEW.
func (s *TeacherLeaveReviewService) loadForDecision(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID) (*model.TeacherLeaveRequest, *model.Class, error) {
	row, err := s.repo.FindByID(ctx, requestID)
	if err != nil {
		return nil, nil, fmt.Errorf("load leave request: %w", err)
	}
	if row == nil {
		return nil, nil, errLeaveRequestNotFound
	}
	if row.TeacherID == actorID {
		return nil, nil, errLeaveSelfReview
	}
	class, err := s.classRepo.GetByID(ctx, row.Session.ClassID)
	if err != nil {
		return nil, nil, fmt.Errorf("load class: %w", err)
	}
	if class == nil {
		return nil, nil, errLeaveRequestNotFound // lớp đã xoá: không còn ai quản lý đơn của lớp
	}
	ok, err := s.leaveDecider(ctx, actorID, isAdmin, class)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		related, err := s.classRepo.IsUserRelatedToClass(ctx, class.ID, actorID)
		if err != nil {
			return nil, nil, fmt.Errorf("check class membership: %w", err)
		}
		if related {
			return nil, nil, errLeaveForbidden
		}
		return nil, nil, errLeaveRequestNotFound
	}
	return row, class, nil
}

// List: classID != nil -> đơn của đúng lớp đó (người không duyệt được lớp nhận 404); nil -> đơn của mọi lớp người gọi duyệt
// được (cùng luật leaveDecider, viết thành điều kiện SQL ở repository). Đơn của chính người gọi không bao giờ có trong danh sách.
func (s *TeacherLeaveReviewService) List(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID *uuid.UUID, status string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error) {
	if status != "" && !containsString(model.TeacherLeaveStatuses, status) {
		return nil, apperr.BadRequestCode(ErrTeacherLeaveInvalidStatus, "Trạng thái lọc không hợp lệ. Dùng một trong: "+strings.Join(model.TeacherLeaveStatuses, ", ")+".")
	}
	page, pageSize = absencePaging(page, pageSize)
	f := repository.TeacherLeaveReviewFilter{ReviewerID: actorID, Status: status, AllClasses: isAdmin && classID == nil}
	if classID != nil {
		class, err := s.classRepo.GetByID(ctx, *classID)
		if err != nil {
			return nil, fmt.Errorf("load class: %w", err)
		}
		if class == nil {
			return nil, apperr.NotFound("Không tìm thấy lớp học.")
		}
		ok, err := s.leaveDecider(ctx, actorID, isAdmin, class)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, apperr.NotFound("Không tìm thấy lớp học.")
		}
		f.ClassIDs = []uuid.UUID{*classID}
	} else if !isAdmin {
		ids, err := s.reviewableClassIDs(ctx, actorID, status)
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
	for i := range rows {
		items[i] = toTeacherLeaveRequestDTO(&rows[i])
	}
	return &dto.TeacherLeaveRequestListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// reviewableClassIDs: lớp có đơn mà actorID (không phải admin) duyệt được — ĐÚNG luật leaveDecider: phần vai trên lớp lọc bằng
// SQL (ReviewCandidateClassIDs), rồi bỏ lớp đang khoá phí sàn (leaveDecider từ chối người không phải admin trên lớp đó). Nhờ
// vậy danh sách không bao giờ hiện đơn mà GET/duyệt trả 404/403. Lớp đã lưu trữ VẪN hiện: vẫn xem và từ chối được (chỉ duyệt bị 409).
func (s *TeacherLeaveReviewService) reviewableClassIDs(ctx context.Context, actorID uuid.UUID, status string) ([]uuid.UUID, error) {
	managed, err := managedOrgIDsOf(ctx, s.classRepo, s.authz, actorID)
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
	row, _, err := s.loadForDecision(ctx, actorID, isAdmin, requestID)
	if err != nil {
		return nil, err
	}
	out := toTeacherLeaveRequestDTO(row)
	return &out, nil
}

// Approve duyệt đơn. Người dạy thay = req.SubstituteTeacherID nếu có (người duyệt chọn/đổi), không thì người giảng viên đã
// đề xuất; có thể không có ai (duyệt nghỉ mà không giao buổi cho người khác, buổi giữ nguyên các giảng viên còn lại).
//
// Thứ tự: quyền -> lớp chưa lưu trữ -> người dạy thay hợp lệ (đọc, ngoài transaction, để báo lỗi sớm) -> transaction: khoá theo
// người dạy thay, kiểm lại lớp chưa lưu trữ và người dạy thay hợp lệ dưới khoá FOR SHARE, khoá dòng buổi, kiểm buổi còn dạy được/không trùng lịch/không đè người dạy thay khác, gán người dạy thay, rồi đổi đơn có điều kiện
// status = pending. Bất kỳ bước nào trong transaction thất bại thì buổi cũng không bị đổi.
func (s *TeacherLeaveReviewService) Approve(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, req dto.ReviewTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error) {
	row, class, err := s.loadForDecision(ctx, actorID, isAdmin, requestID)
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
	return out, nil
}

// Reject từ chối đơn, bắt buộc có lý do. Được cả khi lớp đã lưu trữ hoặc buổi đã huỷ/kết thúc: chỉ đóng đơn, không ghi gì vào lớp.
func (s *TeacherLeaveReviewService) Reject(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, note string) (*dto.TeacherLeaveRequestDTO, error) {
	row, _, err := s.loadForDecision(ctx, actorID, isAdmin, requestID)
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

// managedOrgIDsOf: tổ chức mà userID quản trị lớp (cùng quyền orgClassManagePermission như orgManagesClass). authz nil = không ai.
func managedOrgIDsOf(ctx context.Context, classRepo repository.ClassRepositoryInterface, authz ClassAuthorizer, userID uuid.UUID) ([]uuid.UUID, error) {
	if authz == nil {
		return nil, nil
	}
	orgIDs, err := classRepo.ActiveOrgIDsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	var managed []uuid.UUID
	for _, id := range orgIDs {
		ok, err := authz.HasOrgRolePermission(ctx, userID, id, orgClassManagePermission)
		if err != nil {
			return nil, err
		}
		if ok {
			managed = append(managed, id)
		}
	}
	return managed, nil
}
