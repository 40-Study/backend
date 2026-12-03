package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// AbsenceRequestService — phụ huynh xin phép vắng cho con theo buổi học, giảng viên lớp duyệt (Discord #6, quyết định:
// hành động phụ huynh CHỈ gồm xin phép vắng). Duyệt => điểm danh buổi đó của con thành "excused" trong cùng transaction.
type AbsenceRequestServiceInterface interface {
	Create(ctx context.Context, parentID, childID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error)
	ListForChild(ctx context.Context, parentID, childID uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error)
	Cancel(ctx context.Context, parentID, childID, requestID uuid.UUID) (*dto.AbsenceRequestDTO, error)
	ListForTeacher(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID *uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error)
	Review(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, approve bool, note string) (*dto.AbsenceRequestDTO, error)
}

// absenceNotifier — phần NotificationService cần ở đây. nil = không gửi (test).
type absenceNotifier interface {
	SendNotification(req dto.CreateNotificationDTO) error
}

type AbsenceRequestService struct {
	db           *gorm.DB
	links        repository.ParentStudentRepositoryInterface
	scheduleRepo repository.ScheduleRepositoryInterface
	classRepo    repository.ClassRepositoryInterface
	courseRepo   repository.CourseRepositoryInterface
	authz        ClassAuthorizer
	notifier     absenceNotifier
}

func NewAbsenceRequestService(db *gorm.DB, links repository.ParentStudentRepositoryInterface, scheduleRepo repository.ScheduleRepositoryInterface,
	classRepo repository.ClassRepositoryInterface, courseRepo repository.CourseRepositoryInterface, authz ClassAuthorizer, notifier absenceNotifier) *AbsenceRequestService {
	return &AbsenceRequestService{db: db, links: links, scheduleRepo: scheduleRepo, classRepo: classRepo, courseRepo: courseRepo, authz: authz, notifier: notifier}
}

// Mã lỗi ổn định cho web.
const (
	ErrSessionCancelledCode           = "ERR_SESSION_CANCELLED"
	ErrAbsenceRequestDuplicateCode    = "ERR_ABSENCE_REQUEST_DUPLICATE"
	ErrAbsenceAlreadyApprovedCode     = "ERR_ABSENCE_ALREADY_APPROVED"
	ErrAbsenceRequestNotPendingCode   = "ERR_ABSENCE_REQUEST_NOT_PENDING"
	ErrAbsenceRequestInvalidStatusErr = "ERR_INVALID_STATUS"
)

var (
	errAbsenceRequestNotFound = apperr.NotFound("Không tìm thấy đơn xin phép.")
	errAbsenceSessionNotFound = apperr.NotFound("Không tìm thấy buổi học của lớp mà học sinh đang theo học.")
	errAbsenceDuplicate       = apperr.ConflictCode(ErrAbsenceRequestDuplicateCode, "Đã có một đơn xin phép đang chờ duyệt cho buổi học này.")
	errAbsenceNotPending      = apperr.ConflictCode(ErrAbsenceRequestNotPendingCode, "Đơn xin phép này đã được xử lý.")
)

func (s *AbsenceRequestService) repo(db *gorm.DB) *repository.AbsenceRequestRepository {
	return repository.NewAbsenceRequestRepository(db)
}

// maxListPage: trần số trang của các danh sách đơn (xin phép vắng, xin nghỉ). page cực lớn làm (page-1)*page_size tràn int
// thành OFFSET âm/vô nghĩa; quá trần thì kẹp về trần (trang đó vốn rỗng), cùng cách kẹp page_size.
const maxListPage = 10000

func absencePaging(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if page > maxListPage {
		page = maxListPage
	}
	pageSize = utils.ClampPageSize(pageSize, 20, 50)
	return page, pageSize
}

func validAbsenceStatus(status string) error {
	if status == "" {
		return nil
	}
	for _, st := range model.AbsenceRequestStatuses {
		if st == status {
			return nil
		}
	}
	return apperr.BadRequestCode(ErrAbsenceRequestInvalidStatusErr, "Trạng thái lọc không hợp lệ. Dùng một trong: "+strings.Join(model.AbsenceRequestStatuses, ", ")+".")
}

func (s *AbsenceRequestService) Create(ctx context.Context, parentID, childID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error) {
	if _, err := verifyParentChildRelation(ctx, s.links, parentID, childID); err != nil {
		return nil, err
	}
	sessionID, err := uuid.Parse(req.SessionID)
	if err != nil {
		return nil, apperr.BadRequestCode("ERR_INVALID_ID", "ID buổi học không hợp lệ.")
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, apperr.BadRequestCode("ERR_VALIDATION", "Vui lòng nhập lý do xin phép.")
	}
	// Buổi phải thuộc lớp con ĐANG học (student_classes active); buổi lớp khác trả 404 như buổi không tồn tại.
	session, err := s.scheduleRepo.GetSessionByID(ctx, sessionID)
	if err != nil {
		return nil, fmt.Errorf("load session: %w", err)
	}
	if session == nil {
		return nil, errAbsenceSessionNotFound
	}
	inClass, err := s.scheduleRepo.StudentCanAttendSession(ctx, sessionID, childID)
	if err != nil {
		return nil, fmt.Errorf("check child session membership: %w", err)
	}
	if !inClass {
		return nil, errAbsenceSessionNotFound
	}
	if session.Status == model.SessionCancelled {
		return nil, apperr.ConflictCode(ErrSessionCancelledCode, "Buổi học đã bị huỷ, không cần xin phép.")
	}
	repo := s.repo(s.db)
	row := &model.AbsenceRequest{ParentUserID: parentID, StudentUserID: childID, SessionID: sessionID, Reason: reason, Status: model.AbsenceRequestPending}
	// Ràng buộc nằm ở DB (unique partial index trên đơn pending/approved, xem model.AbsenceRequest), không kiểm-rồi-ghi:
	// hai phụ huynh gửi cùng lúc, hoặc gửi đúng lúc giảng viên vừa duyệt, thì INSERT sau bị DB từ chối. Chỉ SAU khi bị từ
	// chối mới đọc để chọn mã lỗi đúng (đã duyệt hay đang chờ).
	if err := repo.Create(ctx, row); err != nil {
		if isUniqueViolation(err) {
			return nil, s.activeRequestConflict(ctx, childID, sessionID)
		}
		return nil, fmt.Errorf("create absence request: %w", err)
	}
	created, err := s.load(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	s.notifyTeachers(ctx, created)
	return created, nil
}

func (s *AbsenceRequestService) load(ctx context.Context, id uuid.UUID) (*dto.AbsenceRequestDTO, error) {
	row, err := s.repo(s.db).FindByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load absence request: %w", err)
	}
	if row == nil {
		return nil, errAbsenceRequestNotFound
	}
	out := toAbsenceRequestDTO(row)
	return &out, nil
}

func (s *AbsenceRequestService) ListForChild(ctx context.Context, parentID, childID uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error) {
	if err := validAbsenceStatus(status); err != nil {
		return nil, err
	}
	if _, err := verifyParentChildRelation(ctx, s.links, parentID, childID); err != nil {
		return nil, err
	}
	page, pageSize = absencePaging(page, pageSize)
	return s.list(ctx, repository.AbsenceRequestFilter{StudentID: &childID, Status: status}, page, pageSize)
}

func (s *AbsenceRequestService) list(ctx context.Context, f repository.AbsenceRequestFilter, page, pageSize int) (*dto.AbsenceRequestListDTO, error) {
	rows, total, err := s.repo(s.db).List(ctx, f, page, pageSize)
	if err != nil {
		return nil, fmt.Errorf("list absence requests: %w", err)
	}
	items := make([]dto.AbsenceRequestDTO, len(rows))
	for i := range rows {
		items[i] = toAbsenceRequestDTO(&rows[i])
	}
	return &dto.AbsenceRequestListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// Cancel: phụ huynh (bất kỳ phụ huynh nào đang liên kết với con) huỷ đơn còn chờ duyệt của con.
func (s *AbsenceRequestService) Cancel(ctx context.Context, parentID, childID, requestID uuid.UUID) (*dto.AbsenceRequestDTO, error) {
	if _, err := verifyParentChildRelation(ctx, s.links, parentID, childID); err != nil {
		return nil, err
	}
	repo := s.repo(s.db)
	row, err := repo.FindByID(ctx, requestID)
	if err != nil {
		return nil, fmt.Errorf("load absence request: %w", err)
	}
	if row == nil || row.StudentUserID != childID {
		return nil, errAbsenceRequestNotFound
	}
	ok, err := repo.TransitionFromPending(ctx, requestID, model.AbsenceRequestCancelled, nil, nil, time.Now())
	if err != nil {
		return nil, fmt.Errorf("cancel absence request: %w", err)
	}
	if !ok {
		return nil, errAbsenceNotPending
	}
	return s.load(ctx, requestID)
}

// ListForTeacher: classID != nil -> đơn của lớp đó (người quản lý lớp; người khác 404 như danh sách điểm danh buổi).
// classID nil -> đơn của mọi lớp người gọi được phân công dạy (teacher_classes).
func (s *AbsenceRequestService) ListForTeacher(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID *uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error) {
	if err := validAbsenceStatus(status); err != nil {
		return nil, err
	}
	page, pageSize = absencePaging(page, pageSize)
	var classIDs []uuid.UUID
	if classID != nil {
		elevated, err := classAccessAsAdmin(ctx, s.classRepo, s.authz, actorID, *classID, isAdmin)
		if err != nil {
			return nil, classAccessErr(err)
		}
		if err := ensureClassManageOrNotFound(ctx, s.classRepo, s.courseRepo, actorID, *classID, elevated); err != nil {
			return nil, classAccessErr(err)
		}
		classIDs = []uuid.UUID{*classID}
	} else {
		ids, err := s.scheduleRepo.GetTeacherClassIDs(ctx, actorID)
		if err != nil {
			return nil, fmt.Errorf("load teacher classes: %w", err)
		}
		if len(ids) == 0 {
			return &dto.AbsenceRequestListDTO{Items: []dto.AbsenceRequestDTO{}, Page: page, PageSize: pageSize}, nil
		}
		classIDs = ids
	}
	return s.list(ctx, repository.AbsenceRequestFilter{ClassIDs: classIDs, Status: status}, page, pageSize)
}

// GetForTeacher tìm đúng một đơn theo id (không phân trang, không giới hạn số đơn mới nhất). Quyền = quyền xem danh sách của lớp
// của buổi (ListForTeacher); forReview=true đòi thêm quyền ghi và lớp chưa lưu trữ, tức đúng điều kiện của Review. Không thấy
// đơn hoặc không đủ quyền đều trả errAbsenceRequestNotFound.
func (s *AbsenceRequestService) GetForTeacher(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, forReview bool) (*dto.AbsenceRequestDTO, error) {
	row, err := s.repo(s.db).FindByID(ctx, requestID)
	if err != nil {
		return nil, fmt.Errorf("load absence request: %w", err)
	}
	if row == nil {
		return nil, errAbsenceRequestNotFound
	}
	classID := row.Session.ClassID
	if forReview {
		err = ensureClassWriteOpen(ctx, s.classRepo, s.courseRepo, s.authz, actorID, classID, isAdmin)
	} else {
		err = ensureClassManageOrNotFound(ctx, s.classRepo, s.courseRepo, actorID, classID, isAdmin)
	}
	if err != nil {
		if errors.Is(err, ErrClassNotFound) || errors.Is(err, ErrNotClassTeacher) {
			return nil, errAbsenceRequestNotFound
		}
		return nil, classAccessErr(err)
	}
	out := toAbsenceRequestDTO(row)
	return &out, nil
}

// Review duyệt (approve=true) hoặc từ chối đơn. Quyền = quyền GHI điểm danh của lớp của buổi (giảng viên lớp, chủ khoá,
// người tạo lớp, chủ tổ chức, admin) và lớp chưa lưu trữ — cùng luật với điểm danh buổi (ScheduleService).
func (s *AbsenceRequestService) Review(ctx context.Context, actorID uuid.UUID, isAdmin bool, requestID uuid.UUID, approve bool, note string) (*dto.AbsenceRequestDTO, error) {
	row, err := s.repo(s.db).FindByID(ctx, requestID)
	if err != nil {
		return nil, fmt.Errorf("load absence request: %w", err)
	}
	if row == nil {
		return nil, errAbsenceRequestNotFound
	}
	if err := ensureClassWriteOpen(ctx, s.classRepo, s.courseRepo, s.authz, actorID, row.Session.ClassID, isAdmin); err != nil {
		if errors.Is(err, ErrClassNotFound) {
			return nil, errAbsenceRequestNotFound // không thấy lớp thì cũng không thấy đơn của lớp
		}
		return nil, classAccessErr(err)
	}

	var notePtr *string
	if n := strings.TrimSpace(note); n != "" {
		notePtr = &n
	}
	status := model.AbsenceRequestRejected
	if approve {
		status = model.AbsenceRequestApproved
	}
	now := time.Now()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repo := s.repo(tx)
		if approve {
			// Buổi đã huỷ thì không có buổi để vắng: không duyệt (từ chối vẫn được, để đóng đơn). Đọc trạng thái buổi
			// với FOR SHARE trong cùng transaction, nên lệnh huỷ buổi chạy đồng thời phải chờ transaction này xong.
			sessionStatus, err := repo.SessionStatusForShare(ctx, row.SessionID)
			if err != nil {
				return err
			}
			if sessionStatus == string(model.SessionCancelled) {
				return apperr.ConflictCode(ErrSessionCancelledCode, "Buổi học đã bị huỷ nên không duyệt được đơn xin phép. Hãy từ chối đơn này.")
			}
		}
		ok, err := repo.TransitionFromPending(ctx, requestID, status, &actorID, notePtr, now)
		if err != nil {
			return err
		}
		if !ok {
			return errAbsenceNotPending
		}
		if !approve {
			return nil
		}
		return repo.UpsertExcusedAttendance(ctx, row.SessionID, row.StudentUserID, actorID, "Có phép (phụ huynh xin): "+row.Reason)
	})
	if err != nil {
		var known *apperr.KnownError
		if errors.As(err, &known) {
			return nil, err
		}
		return nil, fmt.Errorf("review absence request: %w", err)
	}
	out, err := s.load(ctx, requestID)
	if err != nil {
		return nil, err
	}
	s.notifyParent(out, approve)
	return out, nil
}
