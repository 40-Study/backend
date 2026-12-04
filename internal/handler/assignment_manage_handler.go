package handler

// assignment_manage_handler.go: API quản lý bài tập của giảng viên (trang "Việc cần làm", danh sách có lọc, chi tiết bài với
// các tab Tổng quan / Bài nộp / Chưa nộp / Gia hạn / Cài đặt, badge menu). Mọi phản hồi thành công: { "data": ... }.
// Lỗi: { code, message } (RespondServiceError / assignmentWriteFail).

import (
	"errors"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

type AssignmentManageHandler struct {
	svc         *service.AssignmentManageService
	permChecker *middleware.PermissionChecker
}

func NewAssignmentManageHandler(svc *service.AssignmentManageService, permChecker *middleware.PermissionChecker) *AssignmentManageHandler {
	return &AssignmentManageHandler{svc: svc, permChecker: permChecker}
}

func (h *AssignmentManageHandler) actor(c *fiber.Ctx) (uuid.UUID, bool, error) {
	userID, ok := c.Locals("user_id").(uuid.UUID)
	if !ok {
		return uuid.Nil, false, c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Bạn cần đăng nhập."})
	}
	return userID, true, nil
}

// manageFail: lỗi của nhóm quản lý bài tập (lỗi nghiệp vụ có mã, lớp lưu trữ, sổ điểm đã chốt, không có quyền chấm...).
func manageFail(c *fiber.Ctx, err error) error {
	if code, status := gradebookErrorCode(err); status != 0 {
		return c.Status(status).JSON(fiber.Map{"code": code, "message": err.Error()})
	}
	switch {
	case errors.Is(err, service.ErrNotClassTeacher):
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"code": "ERR_FORBIDDEN", "message": "Bạn không có quyền chấm điểm lớp này."})
	case errors.Is(err, service.ErrClassNotFound):
		return notFoundResponse(c, "Không tìm thấy lớp.")
	}
	return assignmentWriteFail(c, err)
}

func (h *AssignmentManageHandler) assignmentID(c *fiber.Ctx) (uuid.UUID, bool, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return uuid.Nil, false, invalidIDResponse(c, "Mã bài tập không hợp lệ.")
	}
	return id, true, nil
}

// parseBody: body JSON (rỗng = giá trị mặc định) rồi validate.
func parseBody(c *fiber.Ctx, req any) (bool, error) {
	if len(c.Body()) > 0 {
		if err := c.BodyParser(req); err != nil {
			return false, invalidBodyResponse(c, err, nil)
		}
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Dữ liệu không hợp lệ.", "errors": errs})
	}
	return true, nil
}

func csvQuery(c *fiber.Ctx, key string) []string {
	var out []string
	for _, part := range strings.Split(c.Query(key), ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func optionalClassID(c *fiber.Ctx) (*uuid.UUID, bool, error) {
	raw := strings.TrimSpace(c.Query("class_id"))
	if raw == "" {
		return nil, true, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, false, invalidIDResponse(c, "class_id không hợp lệ.")
	}
	return &id, true, nil
}

func optionalTimeQuery(c *fiber.Ctx, key string) (*time.Time, bool, error) {
	raw := strings.TrimSpace(c.Query(key))
	if raw == "" {
		return nil, true, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_TIME", "message": key + " phải theo định dạng RFC3339."})
	}
	return &t, true, nil
}

// scope: ?scope= rỗng / "me" = bài của chính người gọi; "org" = mọi bài của tổ chức đang chọn trong token, chỉ khi người
// gọi có ORG_CLASSES_VIEW / ORG_CLASSES_MANAGE / ORG_ASSIGNMENTS_MANAGE ở tổ chức đó (kiểm lại trong DB ở service).
func (h *AssignmentManageHandler) scope(c *fiber.Ctx, userID uuid.UUID) (service.ManageScope, bool, error) {
	switch strings.TrimSpace(c.Query("scope")) {
	case "", "me":
		return service.ManageScope{}, true, nil
	case "org":
		_, activeOrgID := middleware.ActorScope(c)
		sc, err := h.svc.ResolveOrgScope(c.Context(), userID, activeOrgID)
		if err != nil {
			return sc, false, manageFail(c, err)
		}
		return sc, true, nil
	default:
		return service.ManageScope{}, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_FILTER", "message": "scope phải là me hoặc org.", "value": c.Query("scope")})
	}
}

// Todo GET /teacher/assignments/todo?class_id=&limit=&scope=
func (h *AssignmentManageHandler) Todo(c *fiber.Ctx) error {
	userID, ok, err := h.actor(c)
	if !ok {
		return err
	}
	classID, ok, err := optionalClassID(c)
	if !ok {
		return err
	}
	sc, ok, err := h.scope(c, userID)
	if !ok {
		return err
	}
	out, err := h.svc.Todo(c.Context(), userID, sc, classID, c.QueryInt("limit", 20))
	if err != nil {
		return manageFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// TodoCount GET /teacher/assignments/todo/count?scope=
func (h *AssignmentManageHandler) TodoCount(c *fiber.Ctx) error {
	userID, ok, err := h.actor(c)
	if !ok {
		return err
	}
	sc, ok, err := h.scope(c, userID)
	if !ok {
		return err
	}
	out, err := h.svc.TodoCount(c.Context(), userID, sc)
	if err != nil {
		return manageFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// List GET /teacher/assignments
func (h *AssignmentManageHandler) List(c *fiber.Ctx) error {
	userID, ok, err := h.actor(c)
	if !ok {
		return err
	}
	classID, ok, err := optionalClassID(c)
	if !ok {
		return err
	}
	dueFrom, ok, err := optionalTimeQuery(c, "due_from")
	if !ok {
		return err
	}
	dueTo, ok, err := optionalTimeQuery(c, "due_to")
	if !ok {
		return err
	}
	sc, ok, err := h.scope(c, userID)
	if !ok {
		return err
	}
	out, err := h.svc.ListAssignments(c.Context(), userID, service.TeacherAssignmentQuery{
		ClassID: classID, Statuses: csvQuery(c, "status"), Types: csvQuery(c, "type"), Kinds: csvQuery(c, "kind"),
		DueFrom: dueFrom, DueTo: dueTo, Search: c.Query("q"), Sort: c.Query("sort"),
		Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 20), Scope: sc,
	})
	if err != nil {
		return manageFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// withAssignment: gọi fn với (assignmentID, userID, isAdmin) đã parse; trả { data } hoặc lỗi.
func (h *AssignmentManageHandler) withAssignment(c *fiber.Ctx, status int, fn func(id, userID uuid.UUID, isAdmin bool) (any, error)) error {
	userID, ok, err := h.actor(c)
	if !ok {
		return err
	}
	id, ok, err := h.assignmentID(c)
	if !ok {
		return err
	}
	out, err := fn(id, userID, isAdminActor(c, h.permChecker, userID))
	if err != nil {
		return manageFail(c, err)
	}
	return c.Status(status).JSON(fiber.Map{"data": out})
}

// Stats GET /assignments/:id/stats
func (h *AssignmentManageHandler) Stats(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Stats(c.Context(), id, userID, isAdmin)
	})
}

// Roster GET /assignments/:id/roster?state=&page=&page_size=
func (h *AssignmentManageHandler) Roster(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Roster(c.Context(), id, userID, isAdmin, c.Query("state"), c.QueryInt("page", 1), c.QueryInt("page_size", 50))
	})
}

// Reminders GET /assignments/:id/reminders
func (h *AssignmentManageHandler) Reminders(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Reminders(c.Context(), id, userID, isAdmin)
	})
}

// Remind POST /assignments/:id/reminders
func (h *AssignmentManageHandler) Remind(c *fiber.Ctx) error {
	var req dto.RemindAssignmentDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Remind(c.Context(), id, userID, isAdmin, req)
	})
}

// FinalizeGrades POST /assignments/:id/finalize-grades
func (h *AssignmentManageHandler) FinalizeGrades(c *fiber.Ctx) error {
	var req dto.FinalizeAssignmentGradesDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.FinalizeGrades(c.Context(), id, userID, isAdmin, req)
	})
}

// ZeroGrades POST /assignments/:id/zero-grades
func (h *AssignmentManageHandler) ZeroGrades(c *fiber.Ctx) error {
	var req dto.ZeroGradesDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.ZeroGrades(c.Context(), id, userID, isAdmin, req)
	})
}

// UndoZeroGrades POST /assignments/:id/zero-grades/undo (student_ids bắt buộc)
func (h *AssignmentManageHandler) UndoZeroGrades(c *fiber.Ctx) error {
	var req dto.ZeroGradesUndoDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.UndoZeroGrades(c.Context(), id, userID, isAdmin, req)
	})
}

// Extend POST /assignments/:id/extend
func (h *AssignmentManageHandler) Extend(c *fiber.Ctx) error {
	var req dto.ExtendAssignmentDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Extend(c.Context(), id, userID, isAdmin, req)
	})
}

// Close POST /assignments/:id/close
func (h *AssignmentManageHandler) Close(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Close(c.Context(), id, userID, isAdmin)
	})
}

// Reopen POST /assignments/:id/reopen
func (h *AssignmentManageHandler) Reopen(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Reopen(c.Context(), id, userID, isAdmin)
	})
}

// Duplicate POST /assignments/:id/duplicate
func (h *AssignmentManageHandler) Duplicate(c *fiber.Ctx) error {
	var req dto.DuplicateAssignmentDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusCreated, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.Duplicate(c.Context(), id, userID, isAdmin, req)
	})
}

// Regrade POST /assignments/:id/regrade
func (h *AssignmentManageHandler) Regrade(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusAccepted, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.RequestRegrade(c.Context(), id, userID, isAdmin)
	})
}

// CreateExtensionRequest POST /assignments/:id/extension-requests (học viên)
func (h *AssignmentManageHandler) CreateExtensionRequest(c *fiber.Ctx) error {
	var req dto.CreateExtensionRequestDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	return h.withAssignment(c, fiber.StatusCreated, func(id, userID uuid.UUID, _ bool) (any, error) {
		return h.svc.CreateExtensionRequest(c.Context(), id, userID, req)
	})
}

// ListExtensionRequests GET /assignments/:id/extension-requests?status=
func (h *AssignmentManageHandler) ListExtensionRequests(c *fiber.Ctx) error {
	return h.withAssignment(c, fiber.StatusOK, func(id, userID uuid.UUID, isAdmin bool) (any, error) {
		return h.svc.ListExtensionRequests(c.Context(), id, userID, isAdmin, c.Query("status"))
	})
}

func (h *AssignmentManageHandler) decide(c *fiber.Ctx, approve bool) error {
	userID, ok, err := h.actor(c)
	if !ok {
		return err
	}
	requestID, err := uuid.Parse(c.Params("requestId"))
	if err != nil {
		return invalidIDResponse(c, "Mã yêu cầu gia hạn không hợp lệ.")
	}
	var req dto.DecideExtensionRequestDTO
	if ok, err := parseBody(c, &req); !ok {
		return err
	}
	out, err := h.svc.DecideExtensionRequest(c.Context(), requestID, userID, isAdminActor(c, h.permChecker, userID), approve, req)
	if err != nil {
		return manageFail(c, err)
	}
	return c.JSON(fiber.Map{"data": out})
}

// ApproveExtension POST /extension-requests/:requestId/approve
func (h *AssignmentManageHandler) ApproveExtension(c *fiber.Ctx) error { return h.decide(c, true) }

// RejectExtension POST /extension-requests/:requestId/reject
func (h *AssignmentManageHandler) RejectExtension(c *fiber.Ctx) error { return h.decide(c, false) }
