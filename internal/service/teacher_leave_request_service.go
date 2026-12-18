package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// TeacherLeaveRequestService — giảng viên xin nghỉ một buổi của lớp mình dạy (GET/POST /me/leave-requests, chi tiết, rút đơn).
// Đơn của lớp tổ chức ở trạng thái pending; duyệt/từ chối thuộc luồng quản lý lớp (TeacherLeaveReviewService, /leave-requests).
// Đơn của lớp cá nhân không có ai khác để duyệt nên được tự duyệt ngay khi gửi (leaveAutoApprover).
type TeacherLeaveRequestServiceInterface interface {
	Create(ctx context.Context, teacherID uuid.UUID, req dto.CreateTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error)
	List(ctx context.Context, teacherID uuid.UUID, status string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error)
	Get(ctx context.Context, teacherID, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error)
	Cancel(ctx context.Context, teacherID, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error)
}

// leaveTeacherExistence: phần TeacherRepository cần để kiểm người dạy thay là giảng viên thật.
type leaveTeacherExistence interface {
	Exists(ctx context.Context, id uuid.UUID) (bool, error)
}

// leaveAutoApprover: duyệt ngay đơn vừa tạo của lớp cá nhân (TeacherLeaveReviewService.AutoApprovePersonal).
type leaveAutoApprover interface {
	AutoApprovePersonal(ctx context.Context, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error)
}

type TeacherLeaveRequestService struct {
	repo         *repository.TeacherLeaveRequestRepository
	scheduleRepo repository.ScheduleRepositoryInterface
	classRepo    repository.ClassRepositoryInterface
	teachers     leaveTeacherExistence
	autoApprover leaveAutoApprover // nil = đơn lớp cá nhân cũng chờ duyệt (test)
}

// WithAutoApprover gắn nơi tự duyệt đơn của lớp cá nhân.
func (s *TeacherLeaveRequestService) WithAutoApprover(a leaveAutoApprover) *TeacherLeaveRequestService {
	s.autoApprover = a
	return s
}

func NewTeacherLeaveRequestService(repo *repository.TeacherLeaveRequestRepository, scheduleRepo repository.ScheduleRepositoryInterface,
	classRepo repository.ClassRepositoryInterface, teachers leaveTeacherExistence) *TeacherLeaveRequestService {
	return &TeacherLeaveRequestService{repo: repo, scheduleRepo: scheduleRepo, classRepo: classRepo, teachers: teachers}
}

// Mã lỗi ổn định cho mobile/web.
const (
	ErrTeacherLeaveDuplicateCode    = "ERR_LEAVE_REQUEST_DUPLICATE"
	ErrTeacherLeaveNotPendingCode   = "ERR_LEAVE_REQUEST_NOT_PENDING"
	ErrTeacherLeaveSessionEndedCode = "ERR_SESSION_ALREADY_ENDED"
	// ErrTeacherLeaveSessionStartedCode: duyệt không người dạy thay nhưng buổi đã bắt đầu (không huỷ được); đơn vẫn pending.
	ErrTeacherLeaveSessionStartedCode = "ERR_SESSION_STARTED_NEEDS_SUBSTITUTE"
	ErrTeacherLeaveSubstituteCode     = "ERR_INVALID_SUBSTITUTE"
	ErrTeacherLeaveInvalidStatus      = "ERR_INVALID_STATUS"
)

var (
	errLeaveRequestNotFound = apperr.NotFound("Không tìm thấy đơn xin nghỉ.")
	errLeaveSessionNotFound = apperr.NotFound("Không tìm thấy buổi học của lớp bạn đang dạy.")
	errLeaveDuplicate       = apperr.ConflictCode(ErrTeacherLeaveDuplicateCode, "Bạn đã có một đơn xin nghỉ còn hiệu lực cho buổi học này.")
	errLeaveNotPending      = apperr.ConflictCode(ErrTeacherLeaveNotPendingCode, "Đơn xin nghỉ này đã được xử lý hoặc đã rút.")
)

func (s *TeacherLeaveRequestService) Create(ctx context.Context, teacherID uuid.UUID, req dto.CreateTeacherLeaveRequestDTO) (*dto.TeacherLeaveRequestDTO, error) {
	sessionID, err := uuid.Parse(req.SessionID)
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "ID buổi học không hợp lệ.")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, apperr.BadRequestCode("ERR_VALIDATION", "Vui lòng nhập lý do xin nghỉ.")
	}
	session, err := s.scheduleRepo.GetSessionByID(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	// Chỉ giảng viên được phân công vào lớp của buổi (hoặc được chỉ định dạy thay buổi đó) mới xin nghỉ; người khác 404.
	if session == nil {
		return nil, errLeaveSessionNotFound
	}
	teaches, err := s.teachesSession(ctx, session, teacherID)
	if err != nil {
		return nil, err
	}
	if !teaches {
		return nil, errLeaveSessionNotFound
	}
	if session.Status == model.SessionCancelled {
		return nil, apperr.ConflictCode(ErrSessionCancelledCode, "Buổi học đã bị huỷ, không cần xin nghỉ.")
	}
	if effectiveSessionStatus(session, time.Now()) == model.SessionCompleted {
		return nil, apperr.ConflictCode(ErrTeacherLeaveSessionEndedCode, "Buổi học đã kết thúc, không thể xin nghỉ.")
	}
	substituteID, err := s.checkSubstitute(ctx, session, teacherID, req.SubstituteTeacherID)
	if err != nil {
		return nil, err
	}
	row := &model.TeacherLeaveRequest{TeacherID: teacherID, SessionID: sessionID, Reason: reason, SubstituteTeacherID: substituteID, Status: model.TeacherLeavePending}
	// Chống trùng ở DB (unique partial index trên đơn pending/approved), không kiểm-rồi-ghi: hai lần bấm gửi cùng lúc chỉ một lần lọt.
	if err := s.repo.Create(ctx, row); err != nil {
		if isUniqueViolation(err) {
			return nil, errLeaveDuplicate
		}
		return nil, fmt.Errorf("create leave request: %w", err)
	}
	if s.autoApprover != nil {
		class, err := s.classRepo.GetByID(ctx, session.ClassID)
		if err != nil {
			return nil, fmt.Errorf("load class: %w", err)
		}
		if class != nil && class.OrganizationID == nil {
			return s.autoApprover.AutoApprovePersonal(ctx, row.ID)
		}
	}
	return s.load(ctx, teacherID, row.ID)
}

// teachesSession: giảng viên được phân công vào lớp của buổi, hoặc được chỉ định dạy thay đúng buổi này.
func (s *TeacherLeaveRequestService) teachesSession(ctx context.Context, session *model.ClassSession, teacherID uuid.UUID) (bool, error) {
	if session.SubstituteTeacherID != nil && *session.SubstituteTeacherID == teacherID {
		return true, nil
	}
	return s.classRepo.TeacherClassExists(ctx, session.ClassID, teacherID)
}

// checkSubstitute: người dạy thay (nếu có) phải là giảng viên khác với người xin nghỉ, và với lớp tổ chức phải là thành viên
// đang hoạt động của tổ chức (cùng luật gán giảng viên vào lớp tổ chức). Luật nằm ở validateLeaveSubstitute, dùng chung với lúc duyệt.
func (s *TeacherLeaveRequestService) checkSubstitute(ctx context.Context, session *model.ClassSession, teacherID uuid.UUID, raw *string) (*uuid.UUID, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*raw)
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "ID người dạy thay không hợp lệ.")
	}
	class, err := s.classRepo.GetByID(ctx, session.ClassID)
	if err != nil {
		return nil, fmt.Errorf("load class: %w", err)
	}
	if err := validateLeaveSubstitute(ctx, s.teachers, s.classRepo, class, teacherID, id); err != nil {
		return nil, err
	}
	return &id, nil
}

// validateLeaveSubstitute — SSOT điều kiện người dạy thay, dùng cả lúc gửi đơn (đề xuất) lẫn lúc duyệt (kiểm lại, vì giữa hai
// lúc người đó có thể đã rời tổ chức hoặc mất vai giảng viên): khác người xin nghỉ, là giảng viên đang hoạt động (system role
// TEACHER active), và với lớp tổ chức thì là thành viên active của tổ chức (cùng luật requireOrgMemberTeacher, nhưng KHÔNG
// miễn cho admin: người dạy thay luôn phải thuộc tổ chức sở hữu lớp).
func validateLeaveSubstitute(ctx context.Context, teachers leaveTeacherExistence, classRepo repository.ClassRepositoryInterface,
	class *model.Class, requesterID, substituteID uuid.UUID) error {
	if substituteID == requesterID {
		return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là giảng viên khác với người xin nghỉ.")
	}
	isTeacher, err := teachers.Exists(ctx, substituteID)
	if err != nil {
		return fmt.Errorf("check substitute teacher: %w", err)
	}
	if !isTeacher {
		return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là một giảng viên.")
	}
	if class != nil && class.OrganizationID != nil {
		member, err := classRepo.ActiveOrgMemberExists(ctx, substituteID, *class.OrganizationID)
		if err != nil {
			return fmt.Errorf("check substitute organization: %w", err)
		}
		if !member {
			return apperr.BadRequestCode(ErrTeacherLeaveSubstituteCode, "Người dạy thay phải là thành viên của tổ chức sở hữu lớp.")
		}
	}
	return nil
}

func (s *TeacherLeaveRequestService) load(ctx context.Context, teacherID, id uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	row, err := s.repo.FindByIDForTeacher(ctx, id, teacherID)
	if err != nil {
		return nil, fmt.Errorf("load leave request: %w", err)
	}
	if row == nil {
		return nil, errLeaveRequestNotFound
	}
	items := []dto.TeacherLeaveRequestDTO{toTeacherLeaveRequestDTO(row)}
	if err := s.fillMakeupDates(ctx, []model.TeacherLeaveRequest{*row}, items); err != nil {
		return nil, err
	}
	return &items[0], nil
}

func (s *TeacherLeaveRequestService) Get(ctx context.Context, teacherID, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	return s.load(ctx, teacherID, requestID)
}

func (s *TeacherLeaveRequestService) List(ctx context.Context, teacherID uuid.UUID, status string, page, pageSize int) (*dto.TeacherLeaveRequestListDTO, error) {
	if status != "" && !containsString(model.TeacherLeaveStatuses, status) {
		return nil, apperr.BadRequestCode(ErrTeacherLeaveInvalidStatus, "Trạng thái lọc không hợp lệ. Dùng một trong: "+strings.Join(model.TeacherLeaveStatuses, ", ")+".")
	}
	page, pageSize = absencePaging(page, pageSize)
	rows, total, err := s.repo.ListForTeacher(ctx, teacherID, status, page, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list leave requests: %w", err)
	}
	items := make([]dto.TeacherLeaveRequestDTO, len(rows))
	for i := range rows {
		items[i] = toTeacherLeaveRequestDTO(&rows[i])
	}
	if err := s.fillMakeupDates(ctx, rows, items); err != nil {
		return nil, err
	}
	return &dto.TeacherLeaveRequestListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *TeacherLeaveRequestService) Cancel(ctx context.Context, teacherID, requestID uuid.UUID) (*dto.TeacherLeaveRequestDTO, error) {
	if _, err := s.load(ctx, teacherID, requestID); err != nil { // 404 khi không phải đơn của mình
		return nil, err
	}
	ok, err := s.repo.CancelPending(ctx, requestID, teacherID, time.Now())
	if err != nil {
		return nil, fmt.Errorf("cancel leave request: %w", err)
	}
	if !ok {
		return nil, errLeaveNotPending
	}
	return s.load(ctx, teacherID, requestID)
}

// leaveTeacherName: "" khi chưa nạp người xin nghỉ (json omitempty bỏ field).
func leaveTeacherName(u model.User) string {
	if u.ID == uuid.Nil {
		return ""
	}
	return absenceUserName(u)
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

func toTeacherLeaveRequestDTO(r *model.TeacherLeaveRequest) dto.TeacherLeaveRequestDTO {
	out := dto.TeacherLeaveRequestDTO{
		ID: r.ID, TeacherID: r.TeacherID, TeacherName: leaveTeacherName(r.Teacher), SessionID: r.SessionID, ClassID: r.Session.ClassID, ClassName: r.Session.Class.Name,
		OrganizationID: r.Session.Class.OrganizationID,
		SessionNumber:  r.Session.SessionNumber, SessionDate: r.Session.Date.Format("2006-01-02"),
		StartTime: string(r.Session.StartTime), EndTime: string(r.Session.EndTime), Reason: r.Reason, Status: r.Status,
		SubstituteTeacherID: r.SubstituteTeacherID, ReviewNote: r.ReviewNote, ReviewedBy: r.ReviewedBy, ReviewedAt: r.ReviewedAt,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.Substitute != nil {
		name := absenceUserName(*r.Substitute)
		out.SubstituteTeacherName = &name
	}
	out.SessionOutcome = deriveLeaveSessionOutcome(r)
	return out
}
