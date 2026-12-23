package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/utils"
)

// Lỗi uỷ quyền của assignment (S3). Handler ánh xạ: ErrAssignmentNotFound -> 404 (người gọi không
// có quyền xem thì không được biết assignment có tồn tại), ErrAssignmentForbidden -> 403 (người
// gọi thấy được assignment nhưng không phải chủ), ErrAssignmentTargetRequired -> 400.
var (
	ErrAssignmentNotFound       = errors.New("assignment not found")
	ErrAssignmentForbidden      = errors.New("forbidden: only the owning teacher or an admin can modify this assignment")
	ErrAssignmentTargetRequired = errors.New("session_id or class_id is required")
	// QA4-T01: bài tập đã có bài nộp thì không xoá được (handler -> 409 ERR_ASSIGNMENT_HAS_SUBMISSIONS).
	ErrAssignmentHasSubmissions = errors.New("Bài tập đã có học viên nộp bài nên không thể xoá.")
	// QA4-T08: hạn nộp (end_time) đã qua khi tạo/sửa/công bố (handler -> 400 ERR_DUE_DATE_IN_PAST).
	ErrDueDateInPast = errors.New("Hạn nộp phải ở tương lai.")
)

// ensureDueInFuture (QA4-T08): hạn nộp nil (không có hạn) thì hợp lệ; có hạn thì phải sau thời điểm hiện tại.
func ensureDueInFuture(due *time.Time, now time.Time) error {
	if due != nil && !due.After(now) {
		return ErrDueDateInPast
	}
	return nil
}

// assignmentClassAccess / assignmentSessionGate: hai phép kiểm "thành viên" có sẵn ở nơi khác
// (ClassRepository, LivestreamService) — tái dùng đúng định nghĩa thành viên của chat/bảng trắng
// thay vì tự viết lại, để một học viên bị kick hay đã rời lớp mất quyền xem đề cùng lúc mất quyền chat.
type assignmentClassAccess interface {
	IsUserRelatedToClass(ctx context.Context, classID, userID uuid.UUID) (bool, error)
}
type assignmentSessionGate interface {
	EnsureSessionMember(ctx context.Context, sessionID, userID uuid.UUID) error
}

type AssignmentServiceInterface interface {
	// Create (S3): chỉ chủ của phiên/lớp mà assignment gắn vào (hoặc admin) mới tạo được.
	Create(ctx context.Context, actorID uuid.UUID, isAdmin bool, req dto.CreateAssignmentDTO) (*model.Assignment, error)
	GetByID(ctx context.Context, id uuid.UUID, includeHidden bool) (*model.Assignment, error)
	// GetBySession (S3): chỉ thành viên phiên hoặc chủ phiên mới liệt kê được; thành viên chỉ thấy bản đã publish.
	GetBySession(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error)
	// GetByClass (R4): bài tập của một lớp. Quản lý lớp (GV, chủ khoá, người tạo, admin, chủ/quản trị tổ chức) thấy cả
	// bản nháp, học viên đang học chỉ thấy bản đã công bố; người ngoài (hoặc lớp không tồn tại) nhận ErrClassNotFound.
	GetByClass(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error)
	// GetMine (QA7-S7-09, C16): mọi bài đã công bố học viên thấy được (mọi lớp/phiên đang học), cùng dạng với GetBySession kèm my_submission.
	GetMine(ctx context.Context, actorID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error)
	Update(ctx context.Context, id uuid.UUID, req dto.UpdateAssignmentDTO) (*model.Assignment, error)
	Delete(ctx context.Context, id uuid.UUID) error
	Publish(ctx context.Context, id uuid.UUID, livekitSvc LivekitServiceInterface) (*model.Assignment, error)
	Unpublish(ctx context.Context, id uuid.UUID) (*model.Assignment, error)
	AddTestCase(ctx context.Context, assignmentID uuid.UUID, req dto.CreateTestCaseDTO) (*model.TestCase, error)
	DeleteTestCase(ctx context.Context, assignmentID, testCaseID uuid.UUID) error
	// UpdateTestCase: sửa một test case của bài; đổi input/expected_output/is_hidden thì chấm lại như thêm/xoá.
	UpdateTestCase(ctx context.Context, assignmentID, testCaseID uuid.UUID, req dto.UpdateTestCaseDTO) (*model.TestCase, error)
	ImportTestCases(ctx context.Context, assignmentID uuid.UUID, req dto.ImportTestCasesDTO) ([]model.TestCase, error)
	GetTestCases(ctx context.Context, assignmentID uuid.UUID, includeHidden bool) ([]model.TestCase, error)
	GetSandbox(ctx context.Context, assignmentID uuid.UUID, userID uuid.UUID) (*dto.SandboxResponseDTO, error)
	// CanManage (S2): chủ assignment hoặc admin. Handler sửa bài dùng AssignmentManageService.AuthorizeEdit (thêm chủ tổ chức).
	CanManage(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error)
	// CanView (S3): chủ/admin, hoặc thành viên phiên/lớp của assignment ĐÃ publish.
	CanView(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error)
	// CanSeeAnswerKey: được thấy đáp án trắc nghiệm trong starter_code — CanManage hoặc chủ/quản trị tổ chức của lớp.
	CanSeeAnswerKey(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error)
}

type AssignmentService struct {
	repo           repository.AssignmentRepositoryInterface
	testCaseRepo   repository.TestCaseRepositoryInterface
	submissionRepo repository.SubmissionRepositoryInterface
	classAccess    assignmentClassAccess
	sessionGate    assignmentSessionGate
	orgAccess      assignmentOrgAccess
	classGate      assignmentClassGate
	// testCasesChanged: gọi sau khi thêm/xoá/import test case thành công (chấm lại tự động). nil = không làm gì.
	testCasesChanged func(ctx context.Context, assignmentID uuid.UUID)
	// extensions: hạn riêng đã duyệt của học viên, để danh sách bài trả hạn hiệu lực của người gọi. nil = không có gia hạn.
	extensions assignmentExtensionLookup
	// published: gọi sau khi một bài tập của lớp chuyển từ chưa công bố sang đã công bố (báo học viên). nil = không làm gì.
	published func(ctx context.Context, a *model.Assignment)
}

// SetPublishedHook nối việc báo học viên khi công bố bài (AssignmentManageService.OnAssignmentPublished).
func (s *AssignmentService) SetPublishedHook(fn func(ctx context.Context, a *model.Assignment)) {
	s.published = fn
}

// assignmentExtensionLookup: hạn riêng muộn nhất đã duyệt của một học viên theo từng bài (AssignmentManageService).
type assignmentExtensionLookup interface {
	ApprovedExtensionUntilByAssignment(ctx context.Context, studentID uuid.UUID, assignmentIDs []uuid.UUID) (map[uuid.UUID]time.Time, error)
}

// SetExtensionLookup nối gia hạn riêng vào DTO danh sách bài tập (gọi một lần lúc khởi tạo).
func (s *AssignmentService) SetExtensionLookup(l assignmentExtensionLookup) { s.extensions = l }

// SetTestCasesChangedHook nối việc chấm lại khi đổi test case (AssignmentManageService.OnTestCasesChanged).
func (s *AssignmentService) SetTestCasesChangedHook(fn func(ctx context.Context, assignmentID uuid.UUID)) {
	s.testCasesChanged = fn
}

func (s *AssignmentService) afterTestCasesChanged(ctx context.Context, assignmentID uuid.UUID) {
	if s.testCasesChanged != nil {
		s.testCasesChanged(ctx, assignmentID)
	}
}

// SetOrgAccess nối kiểm tra quyền tổ chức (tuỳ chọn; nil = không ai được nâng quyền).
func (s *AssignmentService) SetOrgAccess(a assignmentOrgAccess) { s.orgAccess = a }

// SetClassGate nối kiểm tra lớp đã lưu trữ (W3-BE). nil = không chặn (test không dựng lớp).
func (s *AssignmentService) SetClassGate(g assignmentClassGate) { s.classGate = g }

// assignmentClassGate: lớp của bài tập phải chưa lưu trữ thì mới ghi được (ErrClassArchived -> 409).
type assignmentClassGate interface {
	EnsureClassWritable(ctx context.Context, classID uuid.UUID) error
}

// requireClassWritableFor: bài tập gắn vào lớp đã lưu trữ thì không sửa/xoá/công bố được. Gọi SAU kiểm quyền ở handler
// (404/403 trước, 409 sau). Bài tập gắn phiên livestream (không có class_id) không bị chặn.
func (s *AssignmentService) requireClassWritableFor(ctx context.Context, assignmentID uuid.UUID) error {
	if s.classGate == nil && !s.hasSessionClassGate() {
		return nil
	}
	assignment, err := s.repo.GetByID(ctx, assignmentID)
	if err != nil {
		return err
	}
	return s.EnsureWritable(ctx, assignment)
}

// assignmentSessionClassGate: phiên live mà bài tập gắn vào thuộc lớp nào, lớp đó đã lưu trữ chưa (LivestreamService).
type assignmentSessionClassGate interface {
	EnsureSessionClassWritable(ctx context.Context, sessionID uuid.UUID) error
}

func (s *AssignmentService) hasSessionClassGate() bool {
	_, ok := s.sessionGate.(assignmentSessionClassGate)
	return ok
}

// EnsureWritable: lớp của bài tập (class_id, hoặc lớp của phiên live nó gắn vào) phải chưa lưu trữ. Không truy ra lớp
// (không có class_id và phiên không tồn tại/không có lớp) thì để nguyên, không chặn.
func (s *AssignmentService) EnsureWritable(ctx context.Context, a *model.Assignment) error {
	if a == nil {
		return nil
	}
	return s.ensureTargetWritable(ctx, a.ClassID, a.SessionID)
}

func (s *AssignmentService) ensureTargetWritable(ctx context.Context, classID, sessionID *uuid.UUID) error {
	if classID != nil && s.classGate != nil {
		if err := s.classGate.EnsureClassWritable(ctx, *classID); err != nil {
			return err
		}
	}
	if sessionID != nil {
		if g, ok := s.sessionGate.(assignmentSessionClassGate); ok {
			return g.EnsureSessionClassWritable(ctx, *sessionID)
		}
	}
	return nil
}

func NewAssignmentService(
	repo repository.AssignmentRepositoryInterface,
	testCaseRepo repository.TestCaseRepositoryInterface,
	submissionRepo repository.SubmissionRepositoryInterface,
	classAccess assignmentClassAccess,
	sessionGate assignmentSessionGate,
) *AssignmentService {
	return &AssignmentService{
		repo:           repo,
		testCaseRepo:   testCaseRepo,
		submissionRepo: submissionRepo,
		classAccess:    classAccess,
		sessionGate:    sessionGate,
	}
}

func (s *AssignmentService) Create(ctx context.Context, actorID uuid.UUID, isAdmin bool, req dto.CreateAssignmentDTO) (*model.Assignment, error) {
	var sessionID *uuid.UUID
	if req.SessionID != "" {
		parsed, err := uuid.Parse(req.SessionID)
		if err != nil {
			return nil, errors.New("invalid session_id")
		}
		sessionID = &parsed
	}

	difficulty := model.DifficultyMedium
	switch req.Difficulty {
	case "easy":
		difficulty = model.DifficultyEasy
	case "hard":
		difficulty = model.DifficultyHard
	}

	timeLimit := req.TimeLimit
	if timeLimit <= 0 {
		timeLimit = 2
	}

	memoryLimit := req.MemoryLimit
	if memoryLimit <= 0 {
		memoryLimit = 256
	}
	if !validJudgeMemoryMB(memoryLimit) {
		return nil, errInvalidMemoryLimit()
	}

	// Parse ClassID if provided
	var classID *uuid.UUID
	if req.ClassID != "" {
		parsed, err := uuid.Parse(req.ClassID)
		if err != nil {
			return nil, errors.New("invalid class_id")
		}
		classID = &parsed
	}

	// S3: assignment không có cột người tạo — "chủ" được suy ra từ phiên/lớp nó gắn vào. Không gắn
	// vào đâu thì sẽ không ai (ngoài admin) quản lý được, nên không cho non-admin tạo. Mỗi nơi được
	// nêu phải qua kiểm riêng, không gộp: nếu gộp, lớp của chính mình che được phiên của người khác.
	if !isAdmin {
		if sessionID == nil && classID == nil {
			return nil, ErrAssignmentTargetRequired
		}
		for _, target := range []struct{ session, class *uuid.UUID }{{sessionID, nil}, {nil, classID}} {
			if target.session == nil && target.class == nil {
				continue
			}
			ok, err := s.repo.CanManageTarget(ctx, target.session, target.class, actorID)
			if err != nil {
				return nil, err
			}
			if !ok {
				return nil, ErrAssignmentForbidden
			}
		}
	}

	// W3-BE: sau kiểm quyền, lớp đích phải chưa lưu trữ (admin cũng không tạo bài vào lớp lưu trữ).
	if err := s.ensureTargetWritable(ctx, classID, sessionID); err != nil {
		return nil, err
	}

	// Default type
	assignmentType := req.Type
	if assignmentType == "" {
		assignmentType = "live_coding"
	}

	assignment := &model.Assignment{
		SessionID:           sessionID,
		ClassID:             classID,
		Type:                assignmentType,
		Title:               req.Title,
		Description:         req.Description,
		Difficulty:          difficulty,
		Language:            req.Language,
		StarterCode:         req.StarterCode,
		TimeLimit:           timeLimit,
		MemoryLimit:         memoryLimit,
		AllowLateSubmission: req.AllowLateSubmission,
		LatePenaltyPercent:  defaultLatePenaltyPercent,
		MaxLateDays:         defaultMaxLateDays,
		GracePeriodMinutes:  defaultGracePeriodMinutes,
	}
	if err := applyLateSettings(assignment, nil, req.LatePenaltyPercent, req.MaxLateDays, req.GracePeriodMinutes); err != nil {
		return nil, err
	}

	var err error
	if assignment.StartTime, err = parseAssignmentTime(req.StartTime, "start_time"); err != nil {
		return nil, err
	}
	if assignment.EndTime, err = parseAssignmentTime(req.EndTime, "end_time"); err != nil {
		return nil, err
	}
	if !timeRangeOK(assignment.StartTime, assignment.EndTime) {
		return nil, errStartAfterEnd
	}

	if err := ensureDueInFuture(assignment.EndTime, time.Now()); err != nil {
		return nil, err
	}

	if err := s.repo.Create(ctx, assignment); err != nil {
		return nil, err
	}

	return assignment, nil
}

func (s *AssignmentService) GetByID(ctx context.Context, id uuid.UUID, includeHidden bool) (*model.Assignment, error) {
	if includeHidden {
		return s.repo.GetByIDWithTestCases(ctx, id)
	}

	assignment, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, nil
	}

	testCases, err := s.testCaseRepo.GetNonHiddenByAssignment(ctx, id)
	if err != nil {
		return nil, err
	}
	assignment.TestCases = testCases

	return assignment, nil
}

func (s *AssignmentService) GetBySession(ctx context.Context, actorID uuid.UUID, isAdmin bool, sessionID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error) {
	// Chủ phiên/admin thấy cả bản nháp; thành viên phiên chỉ thấy bản đã publish; người ngoài
	// nhận 404 (không lộ phiên có tồn tại hay không).
	if g := activePartnerGate(ctx); !isAdmin && g != nil && g.SessionLocked(ctx, sessionID) {
		return nil, ErrPartnerLocked
	}
	canManage := isAdmin
	if !canManage {
		var err error
		if canManage, err = s.repo.CanManageTarget(ctx, &sessionID, nil, actorID); err != nil {
			return nil, err
		}
	}
	if !canManage {
		member, err := s.isSessionMember(ctx, sessionID, actorID)
		if err != nil {
			return nil, err
		}
		if !member {
			return nil, ErrAssignmentNotFound
		}
	}

	// Metadata phải báo đúng page/page_size mà ApplyPagination dùng, không phải số client gửi.
	page, pageSize = utils.NormalizePagination(page, pageSize)
	assignments, total, err := s.repo.GetBySession(ctx, sessionID, page, pageSize, !canManage)
	if err != nil {
		return nil, err
	}

	// Đáp án trắc nghiệm: người quản lý phiên, hoặc chủ/quản trị tổ chức của lớp chứa phiên (chỉ để xem/chấm, không
	// mở quyền sửa). Mọi bài trong trang cùng một phiên nên chỉ tra lớp một lần.
	seeKey := canManage
	if !seeKey && len(assignments) > 0 {
		if seeKey, err = s.orgManagesAssignment(ctx, assignments[0].ID, actorID); err != nil {
			return nil, err
		}
	}
	data, err := s.toResponseDTOsWithMySubmission(ctx, actorID, assignments, !seeKey)
	if err != nil {
		return nil, err
	}

	return &dto.AssignmentListDTO{
		Data:     data,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (s *AssignmentService) GetByClass(ctx context.Context, actorID uuid.UUID, isAdmin bool, classID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error) {
	// Thiếu checker thì fail-closed: không có căn cứ nào để nói người gọi xem được lớp.
	if s.orgAccess == nil {
		return nil, ErrClassNotFound
	}
	// Phí sàn: lớp của đối tác hết hạn khoá học viên và giảng viên; vai tổ chức có quyền đọc bài tập thì CHỈ ĐỌC.
	if !isAdmin && classPartnerLocked(ctx, classID) {
		orgRead, err := s.orgAccess.OrgManagesClass(ctx, classID, actorID)
		if err != nil {
			return nil, err
		}
		if !orgRead {
			return nil, ErrPartnerLocked
		}
	}
	audience, err := s.orgAccess.ClassAudience(ctx, classID, actorID, isAdmin)
	if err != nil {
		return nil, err
	}
	if audience == ClassAudienceNone {
		return nil, ErrClassNotFound
	}

	page, pageSize = utils.NormalizePagination(page, pageSize)
	assignments, total, err := s.repo.GetByClass(ctx, classID, page, pageSize, audience != ClassAudienceManager)
	if err != nil {
		return nil, err
	}
	// Chỉ người quản lý lớp (ClassAudienceManager: GV, chủ khoá, người tạo, admin, chủ/quản trị tổ chức) thấy đáp án
	// trắc nghiệm; học viên nhận bản đã gỡ.
	data, err := s.toResponseDTOsWithMySubmission(ctx, actorID, assignments, audience != ClassAudienceManager)
	if err != nil {
		return nil, err
	}
	if audience == ClassAudienceManager {
		if err := s.fillClassAssignmentCounts(ctx, classID, data); err != nil {
			return nil, err
		}
	}
	return &dto.AssignmentListDTO{Data: data, Total: total, Page: page, PageSize: pageSize}, nil
}

// fillClassAssignmentCounts gắn sĩ số / đã nộp / cần chấm vào từng dòng của trang, một truy vấn gộp cho cả trang.
func (s *AssignmentService) fillClassAssignmentCounts(ctx context.Context, classID uuid.UUID, data []dto.AssignmentResponseDTO) error {
	if len(data) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(data))
	for i := range data {
		ids[i] = data[i].ID
	}
	counts, err := s.repo.ClassAssignmentCounts(ctx, classID, ids)
	if err != nil {
		return err
	}
	for i := range data {
		c := counts[data[i].ID]
		data[i].StudentCount, data[i].SubmittedCount, data[i].NeedsGradingCount = &c.StudentCount, &c.SubmittedCount, &c.NeedsGradingCount
	}
	return nil
}

func (s *AssignmentService) GetMine(ctx context.Context, actorID uuid.UUID, page, pageSize int) (*dto.AssignmentListDTO, error) {
	// page_size > 100 bị kẹp về 100 (không rơi về 20): client xin 200 mà nhận 20 thì vòng duyệt
	// "items.length < PAGE_SIZE" của web dừng sau trang 1. Thiếu/<1 mới về mặc định 20.
	page, pageSize = utils.NormalizePagination(page, pageSize)
	// Phí sàn: bỏ bài của lớp / phiên thuộc đối tác đang hết hạn (học viên không làm được tới khi đối tác gia hạn). Lọc
	// trong truy vấn để total và các trang khớp nhau.
	var locked []uuid.UUID
	if g := activePartnerGate(ctx); g != nil {
		classIDs, err := s.repo.StudentActiveClassIDs(ctx, actorID)
		if err != nil {
			return nil, err
		}
		for _, id := range classIDs {
			if g.ClassLocked(ctx, id) {
				locked = append(locked, id)
			}
		}
	}
	assignments, total, err := s.repo.GetVisibleToStudent(ctx, actorID, locked, page, pageSize)
	if err != nil {
		return nil, err
	}
	// "Bài của tôi" là góc nhìn học viên: luôn gỡ đáp án trắc nghiệm.
	data, err := s.toResponseDTOsWithMySubmission(ctx, actorID, assignments, true)
	if err != nil {
		return nil, err
	}
	return &dto.AssignmentListDTO{Data: data, Total: total, Page: page, PageSize: pageSize}, nil
}

func (s *AssignmentService) Update(ctx context.Context, id uuid.UUID, req dto.UpdateAssignmentDTO) (*model.Assignment, error) {
	if err := s.requireClassWritableFor(ctx, id); err != nil {
		return nil, err
	}
	assignment, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, errors.New("assignment not found")
	}

	if req.Title != nil {
		assignment.Title = *req.Title
	}
	if req.Description != nil {
		assignment.Description = *req.Description
	}
	if req.Difficulty != nil {
		switch *req.Difficulty {
		case "easy":
			assignment.Difficulty = model.DifficultyEasy
		case "medium":
			assignment.Difficulty = model.DifficultyMedium
		case "hard":
			assignment.Difficulty = model.DifficultyHard
		}
	}
	if req.Language != nil {
		assignment.Language = *req.Language
		// A published assignment turned into a code assignment must already have test cases.
		if assignment.IsPublished {
			if err := s.ensureTestCasesForCode(ctx, assignment); err != nil {
				return nil, err
			}
		}
	}
	if req.StarterCode != nil {
		assignment.StarterCode = *req.StarterCode
	}
	if req.TimeLimit != nil {
		assignment.TimeLimit = *req.TimeLimit
	}
	if req.MemoryLimit != nil {
		if !validJudgeMemoryMB(*req.MemoryLimit) {
			return nil, errInvalidMemoryLimit()
		}
		assignment.MemoryLimit = *req.MemoryLimit
	}
	if err := applyLateSettings(assignment, req.AllowLateSubmission, req.LatePenaltyPercent, req.MaxLateDays, req.GracePeriodMinutes); err != nil {
		return nil, err
	}
	newStart, err := parseAssignmentTime(req.StartTime, "start_time")
	if err != nil {
		return nil, err
	}
	newEnd, err := parseAssignmentTime(req.EndTime, "end_time")
	if err != nil {
		return nil, err
	}
	prevStart, prevEnd := assignment.StartTime, assignment.EndTime
	if newStart != nil {
		assignment.StartTime = newStart
	}
	if newEnd != nil {
		t := *newEnd
		// QA4-T08: chỉ kiểm khi hạn nộp THAY ĐỔI — sửa tiêu đề một bài đã quá hạn (web gửi lại end_time cũ)
		// không bị chặn, nhưng đặt một hạn mới đã qua thì bị chặn.
		// So tới giây: API trả end_time dạng RFC3339 (giây), còn dòng đã lưu có thể có micro giây.
		if assignment.EndTime == nil || !assignment.EndTime.Truncate(time.Second).Equal(t.Truncate(time.Second)) {
			if err := ensureDueInFuture(&t, time.Now()); err != nil {
				return nil, err
			}
		}
		assignment.EndTime = &t
	}
	// start_time / end_time THỰC SỰ đổi (so tới giây như trên): sau khi gộp với giá trị đang lưu, start_time phải trước
	// end_time. Gửi lại đúng giá trị cũ (kể cả dòng cũ đang lệch) không bị chặn.
	if (!sameSecond(prevStart, assignment.StartTime) || !sameSecond(prevEnd, assignment.EndTime)) && !timeRangeOK(assignment.StartTime, assignment.EndTime) {
		return nil, errStartAfterEnd
	}

	if err := s.repo.Update(ctx, assignment); err != nil {
		return nil, err
	}

	return assignment, nil
}

// parseAssignmentTime: start_time / end_time client gửi khi tạo / sửa bài. nil hoặc chuỗi rỗng = không gửi; sai RFC3339 ->
// 400 ERR_INVALID_TIME kèm field (trước đây bị bỏ qua im lặng).
func parseAssignmentTime(raw *string, field string) (*time.Time, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		return nil, errManageInvalidTime.WithFields(map[string]any{"field": field})
	}
	return &t, nil
}

// timeRangeOK: thiếu một trong hai mốc thì không xét; có cả hai thì start_time phải trước end_time.
func timeRangeOK(start, end *time.Time) bool {
	return start == nil || end == nil || start.Before(*end)
}

func sameSecond(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Truncate(time.Second).Equal(b.Truncate(time.Second))
}

func (s *AssignmentService) Delete(ctx context.Context, id uuid.UUID) error {
	if err := s.requireClassWritableFor(ctx, id); err != nil {
		return err
	}
	// QA4-T01: xoá bài đã có bài nộp sẽ làm mất bài nộp/điểm của học viên — từ chối thay vì xoá. Kiểm và xoá trong một
	// câu lệnh; không xoá được mà assignment vẫn còn thì là vì có bài nộp.
	deleted, err := s.repo.DeleteIfNoSubmissions(ctx, id)
	if err != nil || deleted {
		return err
	}
	existing, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if existing != nil {
		return ErrAssignmentHasSubmissions
	}
	return nil // không tồn tại (hoặc đã xoá): như repo.Delete trước đây, không lỗi
}

func (s *AssignmentService) Publish(ctx context.Context, id uuid.UUID, livekitSvc LivekitServiceInterface) (*model.Assignment, error) {
	if err := s.requireClassWritableFor(ctx, id); err != nil {
		return nil, err
	}
	assignment, err := s.repo.GetByIDWithSession(ctx, id)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, errors.New("assignment not found")
	}
	// QA4-T08: không công bố một bài đã quá hạn nộp.
	if err := ensureDueInFuture(assignment.EndTime, time.Now()); err != nil {
		return nil, err
	}
	if err := s.ensureTestCasesForCode(ctx, assignment); err != nil {
		return nil, err
	}

	wasPublished := assignment.IsPublished
	if err := s.repo.Publish(ctx, id); err != nil {
		return nil, err
	}
	if !wasPublished && s.published != nil {
		s.published(ctx, assignment)
	}

	// Broadcast to livestream room if session exists
	// BUT skip broadcasting if start_time is in the future (scheduled assignment)
	// Frontend will handle broadcasting when the schedule time arrives
	shouldBroadcast := assignment.Session != nil
	if assignment.StartTime != nil && assignment.StartTime.After(time.Now()) {
		shouldBroadcast = false // Don't broadcast for scheduled assignments
	}

	if shouldBroadcast {
		event := map[string]interface{}{
			"type":          "assignment_published",
			"assignment_id": id.String(),
			"title":         assignment.Title,
			"language":      assignment.Language,
			"difficulty":    string(assignment.Difficulty),
			"timestamp":     time.Now().Format(time.RFC3339),
		}
		if assignment.StartTime != nil {
			event["start_time"] = assignment.StartTime.Format(time.RFC3339)
		}
		if assignment.EndTime != nil {
			event["end_time"] = assignment.EndTime.Format(time.RFC3339)
		}
		eventJSON, _ := json.Marshal(event)

		sendReq := dto.SendDataDTO{
			Data:  string(eventJSON),
			Topic: "collaboration",
		}
		// Dùng SessionID (chính là room name trong LiveKit)
		_ = livekitSvc.SendData(context.Background(), assignment.SessionID.String(), sendReq)
	}

	return s.repo.GetByID(ctx, id)
}

func (s *AssignmentService) Unpublish(ctx context.Context, id uuid.UUID) (*model.Assignment, error) {
	if err := s.requireClassWritableFor(ctx, id); err != nil {
		return nil, err
	}
	if err := s.repo.Unpublish(ctx, id); err != nil {
		return nil, err
	}
	return s.repo.GetByID(ctx, id)
}

func (s *AssignmentService) AddTestCase(ctx context.Context, assignmentID uuid.UUID, req dto.CreateTestCaseDTO) (*model.TestCase, error) {
	if err := s.requireClassWritableFor(ctx, assignmentID); err != nil {
		return nil, err
	}
	testCase := &model.TestCase{
		AssignmentID:   assignmentID,
		Input:          req.Input,
		ExpectedOutput: req.ExpectedOutput,
		IsHidden:       req.IsHidden,
		DisplayOrder:   req.DisplayOrder,
	}

	if err := s.testCaseRepo.Create(ctx, testCase); err != nil {
		return nil, err
	}
	s.afterTestCasesChanged(ctx, assignmentID)

	return testCase, nil
}

func (s *AssignmentService) DeleteTestCase(ctx context.Context, assignmentID, testCaseID uuid.UUID) error {
	if err := s.requireClassWritableFor(ctx, assignmentID); err != nil {
		return err
	}
	// The last test case of a published code assignment stays: without it every submission would
	// be left ungraded. Unpublish first to rebuild the tests.
	assignment, err := s.repo.GetByID(ctx, assignmentID)
	if err != nil {
		return err
	}
	if assignment != nil && assignment.IsPublished && assignmentNeedsTestCases(assignment.Language) {
		tests, err := s.testCaseRepo.GetByAssignment(ctx, assignmentID)
		if err != nil {
			return err
		}
		if len(tests) == 1 && tests[0].ID == testCaseID {
			return ErrAssignmentNoTestCases
		}
	}
	if err := s.testCaseRepo.DeleteFromAssignment(ctx, assignmentID, testCaseID); err != nil {
		return err
	}
	s.afterTestCasesChanged(ctx, assignmentID)
	return nil
}

var errTestCaseNotFound = apperr.NotFound("Không tìm thấy test case.")

// UpdateTestCase: sửa input / expected_output / is_hidden / display_order của một test case thuộc đúng bài (test case bài khác
// hoặc không tồn tại -> 404). Đổi input, expected_output hoặc is_hidden thì gọi cùng hook chấm lại như thêm/xoá test case.
func (s *AssignmentService) UpdateTestCase(ctx context.Context, assignmentID, testCaseID uuid.UUID, req dto.UpdateTestCaseDTO) (*model.TestCase, error) {
	if err := s.requireClassWritableFor(ctx, assignmentID); err != nil {
		return nil, err
	}
	tc, err := s.testCaseRepo.GetFromAssignment(ctx, assignmentID, testCaseID)
	if err != nil {
		return nil, err
	}
	if tc == nil {
		return nil, errTestCaseNotFound
	}
	contentChanged := false
	if req.Input != nil && *req.Input != tc.Input {
		tc.Input, contentChanged = *req.Input, true
	}
	if req.ExpectedOutput != nil && *req.ExpectedOutput != tc.ExpectedOutput {
		tc.ExpectedOutput, contentChanged = *req.ExpectedOutput, true
	}
	// Đổi ẩn/hiện cũng chấm lại: test_results của bài nộp cũ chụp lại theo trạng thái ẩn lúc chấm (test vừa bị ẩn không còn lộ
	// input/output qua kết quả cũ).
	if req.IsHidden != nil && *req.IsHidden != tc.IsHidden {
		tc.IsHidden, contentChanged = *req.IsHidden, true
	}
	if req.DisplayOrder != nil {
		tc.DisplayOrder = *req.DisplayOrder
	}
	updated, err := s.testCaseRepo.UpdateContent(ctx, tc)
	if err != nil {
		return nil, err
	}
	if updated == nil {
		return nil, errTestCaseNotFound
	}
	if contentChanged {
		s.afterTestCasesChanged(ctx, assignmentID)
	}
	return updated, nil
}

// ensureTestCasesForCode: ErrAssignmentNoTestCases for a code assignment without any test case.
func (s *AssignmentService) ensureTestCasesForCode(ctx context.Context, assignment *model.Assignment) error {
	if !assignmentNeedsTestCases(assignment.Language) {
		return nil
	}
	tests, err := s.testCaseRepo.GetByAssignment(ctx, assignment.ID)
	if err != nil {
		return err
	}
	if len(tests) == 0 {
		return ErrAssignmentNoTestCases
	}
	return nil
}

// CanManage (S2): admin luôn được; còn lại phải là chủ assignment (host phiên / giảng viên lớp /
// giảng viên chủ khoá) — xem AssignmentRepository.CanManage.
// CanManageSession: userID quản lý buổi livestream (host, giáo viên lớp, giảng viên khoá) — cùng luật tạo bài theo phiên.
func (s *AssignmentService) CanManageSession(ctx context.Context, userID, sessionID uuid.UUID) (bool, error) {
	return s.repo.CanManageTarget(ctx, &sessionID, nil, userID)
}

func (s *AssignmentService) CanManage(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error) {
	if isAdmin {
		return true, nil
	}
	return s.repo.CanManage(ctx, assignmentID, userID)
}

// orgManagesAssignment: userID là chủ/quản trị tổ chức (orgManagesClass qua assignmentOrgAccess) của lớp chứa bài —
// lớp gắn trực tiếp, hoặc lớp của phiên với bài theo phiên. Không có checker/lớp thì false (thất bại đóng).
func (s *AssignmentService) orgManagesAssignment(ctx context.Context, assignmentID, userID uuid.UUID) (bool, error) {
	if s.orgAccess == nil {
		return false, nil
	}
	a, err := s.repo.GetByIDWithSession(ctx, assignmentID)
	if err != nil || a == nil {
		return false, err
	}
	classID := a.ClassID
	if classID == nil && a.Session != nil {
		classID = &a.Session.ClassID
	}
	if classID == nil {
		return false, nil
	}
	return s.orgAccess.OrgManagesClass(ctx, *classID, userID)
}

// CanSeeAnswerKey: CanManage, hoặc chủ/quản trị tổ chức của lớp chứa bài (họ chấm bài của lớp tổ chức mình nên cần
// đáp án). Chỉ dùng để quyết định gỡ đáp án khỏi bản TRẢ VỀ; không mở quyền sửa bài. Quyền sửa bài là
// AssignmentManageService.AuthorizeEdit (CanManage, admin, hoặc CHỦ tổ chức của lớp — quản trị tổ chức không phải chủ thì không).
func (s *AssignmentService) CanSeeAnswerKey(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error) {
	if ok, err := s.CanManage(ctx, assignmentID, userID, isAdmin); err != nil || ok {
		return ok, err
	}
	return s.orgManagesAssignment(ctx, assignmentID, userID)
}

// isSessionMember: true khi userID là thành viên phiên theo đúng định nghĩa của chat/bảng trắng.
// Không phải thành viên, bị kick hay phiên không còn thì là "không"; lỗi hạ tầng thì trả lỗi để
// handler báo 500 thay vì âm thầm từ chối. Thiếu dependency thì từ chối (fail-closed).
func (s *AssignmentService) isSessionMember(ctx context.Context, sessionID, userID uuid.UUID) (bool, error) {
	if s.sessionGate == nil {
		return false, nil
	}
	err := s.sessionGate.EnsureSessionMember(ctx, sessionID, userID)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrNotSessionMember), errors.Is(err, ErrParticipantKicked), errors.Is(err, ErrSessionNotFound):
		return false, nil
	default:
		return false, err
	}
}

// CanView (S3): admin và chủ luôn xem được (kể cả bản nháp). Người khác chỉ xem được assignment
// ĐÃ publish và chỉ khi là thành viên lớp hoặc phiên mà nó gắn vào — trước đây mọi tài khoản đăng
// nhập đọc được đề, starter_code và test mẫu của bất kỳ assignment nào biết id.
func (s *AssignmentService) CanView(ctx context.Context, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error) {
	assignment, err := s.repo.GetByID(ctx, assignmentID)
	if err != nil {
		return false, err
	}
	if assignment == nil {
		return false, nil
	}
	if isAdmin {
		return true, nil
	}
	// Phí sàn: bài tập của lớp / phiên thuộc đối tác hết hạn không xem / nộp được (kể cả người quản lý đã đổi vai). Vai tổ
	// chức có quyền đọc bài tập của lớp thì CHỈ ĐỌC (quyết định 04/12): vẫn xem được đề.
	if g := activePartnerGate(ctx); g != nil && g.AssignmentLocked(ctx, assignmentID) {
		if org, err := orgManagesAssignmentClass(ctx, s.orgAccess, assignment, userID); err != nil || org {
			return org, err
		}
		return false, ErrPartnerLocked
	}
	if manage, err := s.repo.CanManage(ctx, assignmentID, userID); err != nil || manage {
		return manage, err
	}
	// R4: chủ/quản trị tổ chức của lớp xem được đề (kể cả bản nháp) để chấm bài; chỉ đọc, không nâng CanManage.
	if org, err := orgManagesAssignmentClass(ctx, s.orgAccess, assignment, userID); err != nil || org {
		return org, err
	}
	if !assignment.IsPublished {
		return false, nil
	}
	if assignment.ClassID != nil && s.classAccess != nil {
		related, err := s.classAccess.IsUserRelatedToClass(ctx, *assignment.ClassID, userID)
		if err != nil {
			return false, err
		}
		if related {
			return true, nil
		}
	}
	if assignment.SessionID != nil {
		return s.isSessionMember(ctx, *assignment.SessionID, userID)
	}
	return false, nil
}

func (s *AssignmentService) ImportTestCases(ctx context.Context, assignmentID uuid.UUID, req dto.ImportTestCasesDTO) ([]model.TestCase, error) {
	if err := s.requireClassWritableFor(ctx, assignmentID); err != nil {
		return nil, err
	}
	testCases := make([]model.TestCase, 0, len(req.TestCases))
	for i, tc := range req.TestCases {
		order := tc.DisplayOrder
		if order == 0 {
			order = i + 1
		}
		testCases = append(testCases, model.TestCase{
			AssignmentID:   assignmentID,
			Input:          tc.Input,
			ExpectedOutput: tc.ExpectedOutput,
			IsHidden:       tc.IsHidden,
			DisplayOrder:   order,
		})
	}
	if err := s.testCaseRepo.CreateBatch(ctx, testCases); err != nil {
		return nil, err
	}
	if len(testCases) > 0 {
		s.afterTestCasesChanged(ctx, assignmentID)
	}
	return testCases, nil
}

func (s *AssignmentService) GetTestCases(ctx context.Context, assignmentID uuid.UUID, includeHidden bool) ([]model.TestCase, error) {
	if includeHidden {
		return s.testCaseRepo.GetByAssignment(ctx, assignmentID)
	}
	return s.testCaseRepo.GetNonHiddenByAssignment(ctx, assignmentID)
}

// toResponseDTOsWithMySubmission (QA5 S5-02, contract C1) dựng danh sách DTO và gắn my_submission của actor cho từng
// bài (một truy vấn cho cả trang). submissionRepo nil (test không dựng) = không bài nào có my_submission.
// hideAnswerKey: người gọi không quản lý được bài -> gỡ đáp án trắc nghiệm khỏi starter_code (RedactAnswerKey).
func (s *AssignmentService) toResponseDTOsWithMySubmission(ctx context.Context, actorID uuid.UUID, assignments []model.Assignment, hideAnswerKey bool) ([]dto.AssignmentResponseDTO, error) {
	data := make([]dto.AssignmentResponseDTO, 0, len(assignments))
	for _, a := range assignments {
		d := s.toResponseDTO(a)
		if hideAnswerKey {
			d.StarterCode = RedactAnswerKey(d.StarterCode)
			// Người không quản lý bài (học viên, phụ huynh): bài hẹn giờ chưa tới giờ bắt đầu thì chưa có đề.
			if AssignmentNotStarted(&a, time.Now()) {
				hideAssignmentDTOContentBeforeStart(&d)
			}
		}
		data = append(data, d)
	}
	if len(data) == 0 {
		return data, nil
	}
	if err := s.applyPersonalDeadline(ctx, actorID, assignments, data); err != nil {
		return nil, err
	}
	if s.submissionRepo == nil {
		return data, nil
	}
	ids := make([]uuid.UUID, len(data))
	for i, d := range data {
		ids[i] = d.ID
	}
	mine, err := s.submissionRepo.ListMySubmissionSummaries(ctx, actorID, ids)
	if err != nil {
		return nil, err
	}
	for i := range data {
		if sub, ok := mine[data[i].ID]; ok {
			data[i].MySubmission = toMySubmissionDTO(sub)
		}
	}
	return data, nil
}

// PersonalExtension trả hạn riêng đã duyệt CÓ HIỆU LỰC với bài: chỉ khi bài có hạn nộp và hạn riêng muộn hơn end_time (cùng
// luật với SubmissionService.studentWindow). Ngược lại nil: hạn của người đó vẫn là end_time chung.
func PersonalExtension(endTime, approvedUntil *time.Time) *time.Time {
	if endTime == nil || approvedUntil == nil || !approvedUntil.After(*endTime) {
		return nil
	}
	return approvedUntil
}

// applyPersonalDeadline điền effective_end_time / extension_until / has_extension theo gia hạn riêng đã duyệt của actor
// (data[i] ứng với assignments[i]).
func (s *AssignmentService) applyPersonalDeadline(ctx context.Context, actorID uuid.UUID, assignments []model.Assignment, data []dto.AssignmentResponseDTO) error {
	var until map[uuid.UUID]time.Time
	if s.extensions != nil {
		ids := make([]uuid.UUID, 0, len(data))
		for _, a := range assignments {
			if a.EndTime != nil {
				ids = append(ids, a.ID)
			}
		}
		var err error
		if until, err = s.extensions.ApprovedExtensionUntilByAssignment(ctx, actorID, ids); err != nil {
			return err
		}
	}
	for i := range data {
		d := &data[i]
		d.EffectiveEndTime = d.EndTime
		var approved *time.Time
		if t, ok := until[assignments[i].ID]; ok {
			approved = &t
		}
		if ext := PersonalExtension(assignments[i].EndTime, approved); ext != nil {
			t := ext.Format(time.RFC3339)
			d.EffectiveEndTime, d.ExtensionUntil, d.HasExtension = &t, &t, true
		}
	}
	return nil
}

func toMySubmissionDTO(sub repository.MySubmissionSummary) *dto.MySubmissionDTO {
	out := &dto.MySubmissionDTO{ID: sub.ID, Status: "submitted", SubmittedAt: sub.SubmittedAt.Format(time.RFC3339)}
	if sub.Score != nil && sub.MaxScore != nil {
		score, _ := sub.Score.Float64()
		maxScore, _ := sub.MaxScore.Float64()
		out.Status, out.Score, out.MaxScore = "graded", &score, &maxScore
	}
	return out
}

func (s *AssignmentService) toResponseDTO(a model.Assignment) dto.AssignmentResponseDTO {
	var publishedAt *string
	if a.PublishedAt != nil {
		t := a.PublishedAt.Format(time.RFC3339)
		publishedAt = &t
	}
	var startTime *string
	if a.StartTime != nil {
		t := a.StartTime.Format(time.RFC3339)
		startTime = &t
	}
	var endTime *string
	if a.EndTime != nil {
		t := a.EndTime.Format(time.RFC3339)
		endTime = &t
	}

	var closedAt *string
	if a.ClosedAt != nil {
		t := a.ClosedAt.Format(time.RFC3339)
		closedAt = &t
	}

	className, courseID, courseName := assignmentClassContext(a)
	return dto.AssignmentResponseDTO{
		ClosedAt:            closedAt,
		ID:                  a.ID,
		SessionID:           a.SessionID,
		ClassID:             a.ClassID,
		ClassName:           className,
		CourseID:            courseID,
		CourseName:          courseName,
		Type:                a.Type,
		Title:               a.Title,
		Description:         a.Description,
		Difficulty:          string(a.Difficulty),
		Language:            []string(a.Language),
		AutoGrade:           assignmentAutoGrade([]string(a.Language)),
		StarterCode:         a.StarterCode,
		TimeLimit:           a.TimeLimit,
		MemoryLimit:         a.MemoryLimit,
		DurationMins:        a.DurationMins,
		IsPublished:         a.IsPublished,
		PublishedAt:         publishedAt,
		StartTime:           startTime,
		EndTime:             endTime,
		ShowInRecap:         a.ShowInRecap,
		AllowLateSubmission: a.AllowLateSubmission,
		LatePenaltyPercent:  a.LatePenaltyPercent,
		MaxLateDays:         a.MaxLateDays,
		GracePeriodMinutes:  a.GracePeriodMinutes,
		CreatedAt:           a.CreatedAt.Format(time.RFC3339),
	}
}

// assignmentClassContext: tên lớp và khoá của bài từ quan hệ ĐÃ nạp sẵn (Class, Session.Class); quan hệ chưa nạp thì nil.
// Bài theo lớp lấy lớp trực tiếp; bài theo phiên lấy lớp của phiên, khoá ưu tiên course_id của phiên rồi tới của lớp
// (cùng thứ tự COALESCE với danh sách bài chưa làm của trang khoá học).
func assignmentClassContext(a model.Assignment) (className *string, courseID *uuid.UUID, courseName *string) {
	class := a.Class
	var ownCourse *model.Course
	if class == nil && a.Session != nil {
		class = a.Session.Class
		courseID, ownCourse = a.Session.CourseID, a.Session.Course
	}
	className, courseName = classCourseNames(class, courseID, ownCourse)
	if class != nil && courseID == nil {
		courseID = class.CourseID
	}
	return className, courseID, courseName
}

// classCourseNames: tên lớp và tên khoá từ quan hệ ĐÃ nạp sẵn. Khoá riêng (ownCourseID, vd khoá của buổi live) được ưu
// tiên; không có thì lấy khoá của lớp (class.Course). Quan hệ chưa nạp hoặc đã xoá mềm (GORM không nạp) thì vắng.
func classCourseNames(class *model.Class, ownCourseID *uuid.UUID, ownCourse *model.Course) (className, courseName *string) {
	if class != nil {
		name := class.Name
		className = &name
	}
	course := ownCourse
	if ownCourseID == nil && class != nil {
		course = class.Course
	}
	if course != nil {
		title := course.Title
		courseName = &title
	}
	return className, courseName
}

func (s *AssignmentService) GetSandbox(ctx context.Context, assignmentID uuid.UUID, userID uuid.UUID) (*dto.SandboxResponseDTO, error) {
	assignment, err := s.repo.GetByID(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	if assignment == nil {
		return nil, errors.New("assignment not found")
	}

	sampleTests, err := s.testCaseRepo.GetNonHiddenByAssignment(ctx, assignmentID)
	if err != nil {
		return nil, err
	}

	var sampleTestDTOs []dto.TestCaseResponseDTO
	for _, tc := range sampleTests {
		sampleTestDTOs = append(sampleTestDTOs, dto.TestCaseResponseDTO{
			ID:             tc.ID,
			AssignmentID:   tc.AssignmentID,
			Input:          tc.Input,
			ExpectedOutput: tc.ExpectedOutput,
			IsHidden:       tc.IsHidden,
			DisplayOrder:   tc.DisplayOrder,
		})
	}

	result := &dto.SandboxResponseDTO{
		Assignment:  s.toResponseDTO(*assignment),
		SampleTests: sampleTestDTOs,
	}

	lastSub, err := s.submissionRepo.GetLatestByAssignmentAndUser(ctx, assignmentID, userID)
	if err != nil {
		return nil, err
	}
	if lastSub != nil {
		result.LastSubmission = &dto.SubmissionSnapshotDTO{
			ID:                 lastSub.ID,
			Language:           lastSub.Language,
			Code:               lastSub.Code,
			Verdict:            string(lastSub.Verdict),
			TestCasesPassed:    lastSub.TestCasesPassed,
			TotalTestCases:     lastSub.TotalTestCases,
			Score:              lastSub.Score,
			IsLate:             lastSub.IsLate,
			LatePenaltyPercent: lastSub.LatePenaltyPercent,
			SubmittedAt:        lastSub.CreatedAt.Format(time.RFC3339),
		}
	}

	return result, nil
}
