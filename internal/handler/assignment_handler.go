package handler

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/model"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type AssignmentHandlerInterface interface {
	Create(c *fiber.Ctx) error
	GetByID(c *fiber.Ctx) error
	GetBySession(c *fiber.Ctx) error
	GetByClass(c *fiber.Ctx) error
	GetMine(c *fiber.Ctx) error
	Update(c *fiber.Ctx) error
	Delete(c *fiber.Ctx) error
	Publish(c *fiber.Ctx) error
	Unpublish(c *fiber.Ctx) error
	AddTestCase(c *fiber.Ctx) error
	DeleteTestCase(c *fiber.Ctx) error
	UpdateTestCase(c *fiber.Ctx) error
	ImportTestCases(c *fiber.Ctx) error
	GetTestCases(c *fiber.Ctx) error
	GetSandbox(c *fiber.Ctx) error
}

type AssignmentHandler struct {
	svc         service.AssignmentServiceInterface
	livekitSvc  service.LivekitServiceInterface
	permChecker *middleware.PermissionChecker
	editAuth    assignmentEditAuthorizer
	extensions  assignmentExtensionReader
}

// assignmentExtensionReader: hạn riêng muộn nhất đã duyệt của học viên ở bài (AssignmentManageService.ApprovedExtensionUntil).
type assignmentExtensionReader interface {
	ApprovedExtensionUntil(ctx context.Context, assignmentID, studentID uuid.UUID) (*time.Time, error)
}

// SetExtensionReader nối gia hạn riêng vào GET /assignments/:id (nil = chi tiết bài không có hạn riêng).
func (h *AssignmentHandler) SetExtensionReader(r assignmentExtensionReader) { h.extensions = r }

// assignmentEditAuthorizer: quyền sửa bài (AssignmentManageService.AuthorizeEdit: CanManage, admin, hoặc chủ tổ chức của
// lớp + khoá phí sàn trên đường chủ tổ chức). Lỗi là apperr.KnownError (404 / 403 ERR_FORBIDDEN / 403 PLATFORM_FEE_EXPIRED).
type assignmentEditAuthorizer interface {
	AuthorizeEdit(ctx context.Context, assignmentID, actorID uuid.UUID, isAdmin bool) error
}

// SetEditAuthorizer nối quyền sửa bài theo luật quản lý bài tập (nil = chỉ CanManage/admin như trước).
func (h *AssignmentHandler) SetEditAuthorizer(a assignmentEditAuthorizer) { h.editAuth = a }

func NewAssignmentHandler(svc service.AssignmentServiceInterface, livekitSvc service.LivekitServiceInterface, permChecker *middleware.PermissionChecker) *AssignmentHandler {
	return &AssignmentHandler{svc: svc, livekitSvc: livekitSvc, permChecker: permChecker}
}

// canSeeHiddenTests (S2): trả true khi người gọi là chủ assignment hoặc admin. Trước đây
// ?include_hidden=true do CLIENT tự bật nên học viên nào cũng đọc được input/expected_output của
// test case ẩn. Lỗi tra cứu quyền coi như KHÔNG có quyền (fail-closed).
func (h *AssignmentHandler) canSeeHiddenTests(c *fiber.Ctx, assignmentID uuid.UUID) bool {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return false
	}
	return h.editAllowed(c, assignmentID, userID, isAdminActor(c, h.permChecker, userID))
}

// editAllowed: người gọi sửa được bài (AuthorizeEdit; chưa nối thì CanManage/admin). Mọi lỗi coi như KHÔNG (fail-closed):
// lỗi quyền (404/403/khoá phí sàn, apperr.KnownError) là kết quả bình thường; lỗi khác (DB...) ghi log kèm id bài.
func (h *AssignmentHandler) editAllowed(c *fiber.Ctx, assignmentID, userID uuid.UUID, isAdmin bool) bool {
	var err error
	allowed := false
	if h.editAuth != nil {
		// Người sửa được bài (kể cả chủ tổ chức) cần thấy test ẩn để sửa.
		err = h.editAuth.AuthorizeEdit(c.Context(), assignmentID, userID, isAdmin)
		allowed = err == nil
	} else {
		allowed, err = h.svc.CanManage(c.Context(), assignmentID, userID, isAdmin)
	}
	if err != nil {
		var known *apperr.KnownError
		if !errors.As(err, &known) {
			log.Printf("[assignment] kiểm quyền sửa bài %s: %v", assignmentID, err)
		}
		return false
	}
	return allowed
}

// learnerActiveRole: vai đang dùng là học viên / phụ huynh — không bao giờ sửa bài nên GET chi tiết bỏ qua chuỗi kiểm quyền
// sửa (can_write=false, không truy vấn).
func learnerActiveRole(c *fiber.Ctx) bool {
	role, _ := middleware.ActorScope(c)
	switch role {
	case "STUDENT", "ORG_STUDENT", "PARENT":
		return true
	}
	return false
}

// canSeeAnswerKey: chủ bài/admin hoặc chủ/quản trị tổ chức của lớp được thấy đáp án trắc nghiệm. Lỗi tra cứu coi như
// không được thấy (thất bại đóng).
func (h *AssignmentHandler) canSeeAnswerKey(c *fiber.Ctx, assignmentID uuid.UUID) bool {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return false
	}
	return h.answerKeyAllowed(c, assignmentID, userID, isAdminActor(c, h.permChecker, userID))
}

func (h *AssignmentHandler) answerKeyAllowed(c *fiber.Ctx, assignmentID, userID uuid.UUID, isAdmin bool) bool {
	allowed, err := h.svc.CanSeeAnswerKey(c.Context(), assignmentID, userID, isAdmin)
	return err == nil && allowed
}

// requireAssignmentManager chặn thao tác GHI (sửa/xoá/publish/test case) với người không phải chủ
// assignment/admin. Trả (true, nil) khi được phép; ngược lại đã ghi response và trả (false, err)
// để caller return. Người không xem được assignment (chưa vào lớp/phiên, hoặc bản nháp của người
// khác, hoặc id không tồn tại) nhận 404 giống hệt nhau để không dò được id; người xem được mà
// không phải chủ nhận 403 (cùng quy ước với quiz và exercise sau S2).
func (h *AssignmentHandler) requireAssignmentManager(c *fiber.Ctx, assignmentID uuid.UUID) (bool, error) {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return false, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	isAdmin := isAdminActor(c, h.permChecker, userID)
	if h.editAuth != nil {
		if err := h.editAuth.AuthorizeEdit(c.Context(), assignmentID, userID, isAdmin); err != nil {
			return false, RespondServiceError(c, err, internalErrorMessage)
		}
		return true, nil
	}
	manage, err := h.svc.CanManage(c.Context(), assignmentID, userID, isAdmin)
	if err != nil {
		return false, RespondServiceError(c, err, internalErrorMessage)
	}
	if manage {
		return true, nil
	}
	view, err := h.svc.CanView(c.Context(), assignmentID, userID, isAdmin)
	if err != nil {
		return false, RespondServiceError(c, err, internalErrorMessage)
	}
	if !view {
		return false, c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "assignment not found"})
	}
	return false, c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": service.ErrAssignmentForbidden.Error()})
}

// requireAssignmentViewer chặn ĐỌC assignment với người không xem được: trả 404 (xem ở trên).
func (h *AssignmentHandler) requireAssignmentViewer(c *fiber.Ctx, assignmentID uuid.UUID) (bool, error) {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return false, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	return h.requireViewerAs(c, assignmentID, userID, isAdminActor(c, h.permChecker, userID))
}

// requireViewerAs: requireAssignmentViewer với người gọi / isAdmin đã tra sẵn.
func (h *AssignmentHandler) requireViewerAs(c *fiber.Ctx, assignmentID, userID uuid.UUID, isAdmin bool) (bool, error) {
	view, err := h.svc.CanView(c.Context(), assignmentID, userID, isAdmin)
	if err != nil {
		return false, RespondServiceError(c, err, internalErrorMessage)
	}
	if !view {
		return false, c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "assignment not found"})
	}
	return true, nil
}

func (h *AssignmentHandler) Create(c *fiber.Ctx) error {
	var req dto.CreateAssignmentDTO
	if err := c.BodyParser(&req); err != nil {
		return invalidBodyResponse(c, err, nil)
	}

	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}

	assignment, err := h.svc.Create(c.Context(), userID, isAdminActor(c, h.permChecker, userID), req)
	if err != nil {
		switch {
		case errors.Is(err, service.ErrAssignmentForbidden):
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": service.ErrAssignmentForbidden.Error()})
		case errors.Is(err, service.ErrAssignmentTargetRequired):
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": service.ErrAssignmentTargetRequired.Error()})
		}
		return assignmentWriteFail(c, err)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Assignment created",
		"data":    assignment,
	})
}

func (h *AssignmentHandler) GetByID(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	isAdmin := isAdminActor(c, h.permChecker, userID)

	// S3: người không xem được assignment (chưa vào lớp/phiên, bản nháp của người khác) nhận 404.
	if ok, err := h.requireViewerAs(c, id, userID, isAdmin); !ok {
		return err
	}

	// Một lần kiểm quyền sửa dùng chung cho include_hidden, can_write và đáp án. Vai học viên/phụ huynh không bao giờ
	// can_write nên chỉ kiểm khi họ tự bật include_hidden (như trước).
	// S2: include_hidden chỉ có hiệu lực với người sửa được bài; người khác bị hạ về false
	// (vẫn nhận bài, chỉ không có test case ẩn) thay vì báo lỗi để không lộ sự tồn tại của test ẩn.
	// can_write: chỉ để client ẩn/hiện nút sửa; các route ghi vẫn tự kiểm quyền.
	wantHidden := c.QueryBool("include_hidden", false)
	learner := learnerActiveRole(c)
	canEdit := false
	if wantHidden || !learner {
		canEdit = h.editAllowed(c, id, userID, isAdmin)
	}
	includeHidden := wantHidden && canEdit
	canWrite := canEdit && !learner

	assignment, err := h.svc.GetByID(c.Context(), id, includeHidden)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	if assignment == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "assignment not found"})
	}
	// Đáp án trắc nghiệm trong starter_code chỉ dành cho chủ bài/admin và chủ/quản trị tổ chức của lớp. Bản trong DB
	// giữ nguyên để chấm điểm; chỉ bản trả về bị gỡ. Sửa được bài thì sửa được cả starter_code nên thấy đáp án.
	if !canEdit && !h.answerKeyAllowed(c, id, userID, isAdmin) {
		assignment.StarterCode = service.RedactAnswerKey(assignment.StarterCode)
		// Bài hẹn giờ chưa tới giờ bắt đầu: học viên/phụ huynh chỉ thấy tên bài và mốc giờ, chưa có đề và test.
		if service.AssignmentNotStarted(assignment, time.Now()) {
			service.HideAssignmentContentBeforeStart(assignment)
		}
	}

	detail := assignmentDetailResponse{Assignment: assignment, CanWrite: canWrite, EffectiveEndTime: assignment.EndTime}
	if h.extensions != nil {
		until, err := h.extensions.ApprovedExtensionUntil(c.Context(), id, userID)
		if err != nil {
			return RespondServiceError(c, err, internalErrorMessage)
		}
		if ext := service.PersonalExtension(assignment.EndTime, until); ext != nil {
			detail.EffectiveEndTime, detail.ExtensionUntil, detail.HasExtension = ext, ext, true
		}
	}
	return c.JSON(fiber.Map{"data": detail})
}

// assignmentDetailResponse: GET /assignments/:id = các trường của bài + can_write + hạn nộp của người gọi
// (effective_end_time = extension_until khi được duyệt gia hạn riêng muộn hơn end_time, không thì = end_time).
type assignmentDetailResponse struct {
	*model.Assignment
	CanWrite         bool       `json:"can_write"`
	EffectiveEndTime *time.Time `json:"effective_end_time,omitempty"`
	ExtensionUntil   *time.Time `json:"extension_until,omitempty"`
	HasExtension     bool       `json:"has_extension"`
}

func (h *AssignmentHandler) GetBySession(c *fiber.Ctx) error {
	sessionIDStr := c.Query("session_id")
	if sessionIDStr == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "session_id is required"})
	}
	sessionID, err := uuid.Parse(sessionIDStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid session_id"})
	}

	page := c.QueryInt("page", 1)
	pageSize := c.QueryInt("page_size", 20)

	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}

	result, err := h.svc.GetBySession(c.Context(), userID, isAdminActor(c, h.permChecker, userID), sessionID, page, pageSize)
	if err != nil {
		if errors.Is(err, service.ErrAssignmentNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "session not found"})
		}
		return RespondServiceError(c, err, internalErrorMessage)
	}

	return c.JSON(result)
}

// GetByClass: GET /api/classes/:classId/assignments. Cùng envelope với GET /assignments?session_id=.
// Lớp không xem được (hoặc không tồn tại) là 404, không lộ lớp có tồn tại hay không.
func (h *AssignmentHandler) GetByClass(c *fiber.Ctx) error {
	classID, err := uuid.Parse(c.Params("classId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid class id"})
	}
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}

	result, err := h.svc.GetByClass(c.Context(), userID, isAdminActor(c, h.permChecker, userID), classID, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		if errors.Is(err, service.ErrClassNotFound) {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "class not found"})
		}
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(result)
}

// GetMine: GET /api/me/assignments (QA7-S7-09, C16). Một request thay cho N request theo phiên: mọi bài tập đã công bố
// của các lớp/phiên người gọi đang học, cùng envelope và dạng phần tử (kèm my_submission) với GET /assignments?session_id=.
func (h *AssignmentHandler) GetMine(c *fiber.Ctx) error {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}
	result, err := h.svc.GetMine(c.Context(), userID, c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.JSON(result)
}

func (h *AssignmentHandler) Update(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	var req dto.UpdateAssignmentDTO
	if err := c.BodyParser(&req); err != nil {
		return invalidBodyResponse(c, err, nil)
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return fieldValidationFailed(c, errs...)
	}

	assignment, err := h.svc.Update(c.Context(), id, req)
	if err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.JSON(fiber.Map{"message": "Assignment updated", "data": assignment})
}

func (h *AssignmentHandler) Delete(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	if err := h.svc.Delete(c.Context(), id); err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.JSON(fiber.Map{"message": "Assignment deleted"})
}

func (h *AssignmentHandler) Publish(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	assignment, err := h.svc.Publish(c.Context(), id, h.livekitSvc)
	if err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.JSON(fiber.Map{"message": "Assignment published", "data": assignment})
}

func (h *AssignmentHandler) Unpublish(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	assignment, err := h.svc.Unpublish(c.Context(), id)
	if err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.JSON(fiber.Map{"message": "Assignment unpublished", "data": assignment})
}

func (h *AssignmentHandler) AddTestCase(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	var req dto.CreateTestCaseDTO
	if err := c.BodyParser(&req); err != nil {
		return invalidBodyResponse(c, err, nil)
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return fieldValidationFailed(c, errs...)
	}

	testCase, err := h.svc.AddTestCase(c.Context(), id, req)
	if err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Test case added",
		"data":    testCase,
	})
}

func (h *AssignmentHandler) DeleteTestCase(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}
	tcID, err := uuid.Parse(c.Params("tcId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid test case id"})
	}
	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	if err := h.svc.DeleteTestCase(c.Context(), id, tcID); err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.JSON(fiber.Map{"message": "Test case deleted"})
}

// UpdateTestCase: PUT /api/assignments/:id/testcases/:tcId — sửa một test case (quyền sửa bài). Body UpdateTestCaseDTO.
func (h *AssignmentHandler) UpdateTestCase(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}
	tcID, err := uuid.Parse(c.Params("tcId"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid test case id"})
	}
	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}
	var req dto.UpdateTestCaseDTO
	if err := c.BodyParser(&req); err != nil {
		return invalidBodyResponse(c, err, nil)
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return fieldValidationFailed(c, errs...)
	}
	testCase, err := h.svc.UpdateTestCase(c.Context(), id, tcID, req)
	if err != nil {
		return assignmentWriteFail(c, err)
	}
	return c.JSON(fiber.Map{"message": "Test case updated", "data": testCase})
}

func (h *AssignmentHandler) ImportTestCases(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentManager(c, id); !ok {
		return err
	}

	var req dto.ImportTestCasesDTO
	if err := c.BodyParser(&req); err != nil {
		return invalidBodyResponse(c, err, nil)
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return fieldValidationFailed(c, errs...)
	}

	testCases, err := h.svc.ImportTestCases(c.Context(), id, req)
	if err != nil {
		return assignmentWriteFail(c, err)
	}

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"message": "Test cases imported",
		"count":   len(testCases),
		"data":    testCases,
	})
}

func (h *AssignmentHandler) GetTestCases(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	if ok, err := h.requireAssignmentViewer(c, id); !ok {
		return err
	}

	includeHidden := c.QueryBool("include_hidden", false) && h.canSeeHiddenTests(c, id)

	testCases, err := h.svc.GetTestCases(c.Context(), id, includeHidden)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	if !includeHidden && len(testCases) > 0 {
		// Học viên chưa được xem test của bài hẹn giờ trước giờ bắt đầu: trả rỗng như bài chưa có test công khai.
		assignment, err := h.svc.GetByID(c.Context(), id, false)
		if err != nil {
			return RespondServiceError(c, err, internalErrorMessage)
		}
		if service.AssignmentNotStarted(assignment, time.Now()) && !h.canSeeAnswerKey(c, id) {
			testCases = []model.TestCase{}
		}
	}

	return c.JSON(fiber.Map{"data": testCases})
}

func (h *AssignmentHandler) GetSandbox(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid id"})
	}

	userIDVal := c.Locals("user_id")
	if userIDVal == nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	userID := userIDVal.(uuid.UUID)

	if ok, err := h.requireAssignmentViewer(c, id); !ok {
		return err
	}
	result, err := h.svc.GetSandbox(c.Context(), id, userID)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	if result == nil {
		return c.JSON(result)
	}
	seeKey := h.canSeeAnswerKey(c, id)
	// Màn làm bài của học viên chưa mở trước giờ bắt đầu (người quản lý bài vẫn mở để thử).
	if !seeKey && sandboxNotStarted(result, time.Now()) {
		return respondContestError(c, service.ErrAssignmentNotStarted)
	}
	// Sandbox là màn làm bài của học viên: gỡ đáp án trắc nghiệm trừ khi người gọi là chủ bài/admin/chủ tổ chức.
	if !seeKey {
		result.Assignment.StarterCode = service.RedactAnswerKey(result.Assignment.StarterCode)
	}

	return c.JSON(result)
}

// sandboxNotStarted: start_time (RFC3339) của bài trong sandbox còn ở tương lai.
func sandboxNotStarted(r *dto.SandboxResponseDTO, now time.Time) bool {
	if r.Assignment.StartTime == nil {
		return false
	}
	start, err := time.Parse(time.RFC3339, *r.Assignment.StartTime)
	return err == nil && start.After(now)
}
