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

// AbsenceRequestService — xin phép vắng theo buổi học: phụ huynh xin cho con (Discord #6) hoặc học sinh tự xin; giảng viên
// lớp duyệt. Chỉ xin được trước giờ bắt đầu buổi; có cảnh báo nghỉ nhiều (absence_request_stats.go) cần xác nhận nhưng không
// chặn. Duyệt => điểm danh buổi đó thành "excused" trong cùng transaction (chỉ khi chưa điểm danh hoặc đang "absent").
type AbsenceRequestServiceInterface interface {
	Create(ctx context.Context, parentID, childID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error)
	PreviewForChild(ctx context.Context, parentID, childID uuid.UUID, sessionID string) (*dto.AbsencePreviewDTO, error)
	CreateForStudent(ctx context.Context, studentID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error)
	PreviewForStudent(ctx context.Context, studentID uuid.UUID, sessionID string) (*dto.AbsencePreviewDTO, error)
	ListForStudent(ctx context.Context, studentID uuid.UUID, status string, page, pageSize int) (*dto.AbsenceRequestListDTO, error)
	CancelForStudent(ctx context.Context, studentID, requestID uuid.UUID) (*dto.AbsenceRequestDTO, error)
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
	// Học sinh tự xin phép + cảnh báo nghỉ nhiều.
	ErrSessionAlreadyStartedCode      = "ERR_SESSION_ALREADY_STARTED"  // 422: chỉ xin trước giờ bắt đầu buổi
	ErrAbsenceConfirmRequiredCode     = "ERR_ABSENCE_CONFIRM_REQUIRED" // 409: có cảnh báo nghỉ nhiều mà chưa xác nhận
	ErrAbsenceRequestNotRequesterCode = "ERR_ABSENCE_NOT_REQUESTER"    // 403: học sinh huỷ đơn do phụ huynh gửi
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

// Create: phụ huynh xin phép cho con (chỉ trước giờ bắt đầu buổi, có cảnh báo nghỉ nhiều cần xác nhận như học sinh).
func (s *AbsenceRequestService) Create(ctx context.Context, parentID, childID uuid.UUID, req dto.CreateAbsenceRequestDTO) (*dto.AbsenceRequestDTO, error) {
	if _, err := verifyParentChildRelation(ctx, s.links, parentID, childID); err != nil {
		return nil, err
	}
	return s.create(ctx, absenceRequester{id: parentID, role: model.AbsenceRequesterParent}, childID, req)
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
	s.attachStats(ctx, []*dto.AbsenceRequestDTO{&out})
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
	ptrs := make([]*dto.AbsenceRequestDTO, len(rows))
	for i := range rows {
		items[i] = toAbsenceRequestDTO(&rows[i])
		ptrs[i] = &items[i]
	}
	s.attachStats(ctx, ptrs)
	return &dto.AbsenceRequestListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// Cancel: phụ huynh (bất kỳ phụ huynh nào đang liên kết với con) huỷ đơn còn chờ duyệt do phụ huynh gửi. Đơn con tự gửi
// -> 403 ERR_ABSENCE_NOT_REQUESTER (phụ huynh chỉ nhận thông báo, giảng viên duyệt).
func (s *AbsenceRequestService) Cancel(ctx context.Context, parentID, childID, requestID uuid.UUID) (*dto.AbsenceRequestDTO, error) {
	if _, err := verifyParentChildRelation(ctx, s.links, parentID, childID); err != nil {
		return nil, err
	}
	row, err := s.repo(s.db).FindByID(ctx, requestID)
	if err != nil {
		return nil, fmt.Errorf("load absence request: %w", err)
	}
	if row == nil || row.StudentUserID != childID {
		return nil, errAbsenceRequestNotFound
	}
	// Đơn con tự gửi: phụ huynh chỉ được báo, không quyết định (huỷ = từ chối thay giảng viên).
	if row.RequesterRole == model.AbsenceRequesterStudent {
		return nil, errAbsenceParentCannotCancel
	}
	return s.cancelPending(ctx, requestID)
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
		elevated, err := classReadAccessAsAdmin(ctx, s.classRepo, s.authz, actorID, *classID, isAdmin, orgScheduleReadPerms)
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
		err = ensureClassWriteOpenOrg(ctx, s.classRepo, s.courseRepo, s.authz, actorID, classID, isAdmin, orgScheduleWritePerms)
	} else {
		// Cùng luật với ListForTeacher(classID): quyền đọc lịch của tổ chức (orgScheduleReadPerms) cũng xem được đơn.
		var elevated bool
		if elevated, err = classReadAccessAsAdmin(ctx, s.classRepo, s.authz, actorID, classID, isAdmin, orgScheduleReadPerms); err == nil {
			err = ensureClassManageOrNotFound(ctx, s.classRepo, s.courseRepo, actorID, classID, elevated)
		}
	}
	if err != nil {
		if errors.Is(err, ErrClassNotFound) || errors.Is(err, ErrNotClassTeacher) {
			return nil, errAbsenceRequestNotFound
		}
		return nil, classAccessErr(err)
	}
	out := toAbsenceRequestDTO(row)
	s.attachStats(ctx, []*dto.AbsenceRequestDTO{&out})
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
	if err := ensureClassWriteOpenOrg(ctx, s.classRepo, s.courseRepo, s.authz, actorID, row.Session.ClassID, isAdmin, orgScheduleWritePerms); err != nil {
		if errors.Is(err, ErrClassNotFound) {
			return nil, errAbsenceRequestNotFound // không thấy lớp thì cũng không thấy đơn của lớp
		}
		return nil, classAccessErr(err)
	}

	var notePtr *string
	if n := strings.TrimSpace(note); n != "" {
		notePtr = &n
	}
	// Từ chối bắt buộc có lý do (học viên/phụ huynh cần biết vì sao); duyệt thì ghi chú vẫn tuỳ chọn. Kiểm SAU quyền để
	// người không có quyền vẫn nhận 403/404 như trước.
	if !approve && notePtr == nil {
		return nil, apperr.BadRequestCode("ERR_VALIDATION", "Vui lòng nhập lý do từ chối.")
	}
	status := model.AbsenceRequestRejected
	if approve {
		status = model.AbsenceRequestApproved
	}
	now := time.Now()
	attendanceUpdated := false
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
		// Chỉ đổi khi chưa điểm danh hoặc đang "absent"; có mặt/đi muộn giữ nguyên (đơn vẫn được duyệt).
		attendanceUpdated, err = repo.UpsertExcusedAttendance(ctx, row.SessionID, row.StudentUserID, actorID, excusedAttendanceNote(row)+row.Reason)
		return err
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
	if approve {
		out.AttendanceUpdated = &attendanceUpdated
	}
	s.notifyReviewResult(ctx, out, approve)
	return out, nil
}
