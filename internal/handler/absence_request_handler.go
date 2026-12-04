package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// AbsenceRequestHandler — xin phép vắng (Discord #6): phía phụ huynh /parent/children/:id/absence-requests, phía học sinh
// /student/absence-requests, phía giảng viên /absence-requests.
type AbsenceRequestHandler struct {
	svc         service.AbsenceRequestServiceInterface
	permChecker *middleware.PermissionChecker
}

func NewAbsenceRequestHandler(svc service.AbsenceRequestServiceInterface, permChecker *middleware.PermissionChecker) *AbsenceRequestHandler {
	return &AbsenceRequestHandler{svc: svc, permChecker: permChecker}
}

func absenceValidationFailed(c *fiber.Ctx, errs interface{}) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_VALIDATION", "message": "Dữ liệu không hợp lệ.", "errors": errs})
}

// Create POST /parent/children/:id/absence-requests
func (h *AbsenceRequestHandler) Create(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	req, valid, resp := parseCreateAbsence(c)
	if !valid {
		return resp
	}
	out, svcErr := h.svc.Create(c.Context(), parentID, childID, req)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": out})
}

// ListForChild GET /parent/children/:id/absence-requests?status=&page=&page_size=
func (h *AbsenceRequestHandler) ListForChild(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	out, svcErr := h.svc.ListForChild(c.Context(), parentID, childID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// Cancel POST /parent/children/:id/absence-requests/:requestId/cancel
func (h *AbsenceRequestHandler) Cancel(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	requestID, perr := uuid.Parse(c.Params("requestId"))
	if perr != nil {
		return invalidIDResponse(c, "ID đơn xin phép không hợp lệ.")
	}
	out, svcErr := h.svc.Cancel(c.Context(), parentID, childID, requestID)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// ListForTeacher GET /absence-requests?class_id=&status=&page=&page_size=
func (h *AbsenceRequestHandler) ListForTeacher(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}
	var classID *uuid.UUID
	if raw := c.Query("class_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalidIDResponse(c, "ID lớp học không hợp lệ.")
		}
		classID = &id
	}
	out, err := h.svc.ListForTeacher(c.Context(), userID, isAdminActor(c, h.permChecker, userID), classID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// Approve POST /absence-requests/:requestId/approve
func (h *AbsenceRequestHandler) Approve(c *fiber.Ctx) error { return h.review(c, true) }

// Reject POST /absence-requests/:requestId/reject
func (h *AbsenceRequestHandler) Reject(c *fiber.Ctx) error { return h.review(c, false) }

func (h *AbsenceRequestHandler) review(c *fiber.Ctx, approve bool) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}
	requestID, err := uuid.Parse(c.Params("requestId"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin phép không hợp lệ.")
	}
	var req dto.ReviewAbsenceRequestDTO
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
		}
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return absenceValidationFailed(c, errs)
	}
	out, err := h.svc.Review(c.Context(), userID, isAdminActor(c, h.permChecker, userID), requestID, approve, req.Note)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

func absenceUnauthorized(c *fiber.Ctx) error {
	return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
}

// parseCreateAbsence đọc + kiểm body gửi đơn; ok=false thì đã trả lỗi qua `resp`.
func parseCreateAbsence(c *fiber.Ctx) (req dto.CreateAbsenceRequestDTO, ok bool, resp error) {
	if err := c.BodyParser(&req); err != nil {
		return req, false, c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return req, false, absenceValidationFailed(c, errs)
	}
	return req, true, nil
}

// PreviewForChild GET /parent/children/:id/absence-requests/preview?session_id=
func (h *AbsenceRequestHandler) PreviewForChild(c *fiber.Ctx) error {
	parentID, childID, ok, err := parentChildIDs(c)
	if !ok {
		return err
	}
	out, svcErr := h.svc.PreviewForChild(c.Context(), parentID, childID, c.Query("session_id"))
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// PreviewForStudent GET /student/absence-requests/preview?session_id=
func (h *AbsenceRequestHandler) PreviewForStudent(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return absenceUnauthorized(c)
	}
	out, err := h.svc.PreviewForStudent(c.Context(), userID, c.Query("session_id"))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// CreateForStudent POST /student/absence-requests
func (h *AbsenceRequestHandler) CreateForStudent(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return absenceUnauthorized(c)
	}
	req, valid, resp := parseCreateAbsence(c)
	if !valid {
		return resp
	}
	out, err := h.svc.CreateForStudent(c.Context(), userID, req)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": out})
}

// ListForStudent GET /student/absence-requests?status=&page=&page_size=
func (h *AbsenceRequestHandler) ListForStudent(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return absenceUnauthorized(c)
	}
	out, err := h.svc.ListForStudent(c.Context(), userID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// CancelForStudent POST /student/absence-requests/:requestId/cancel
func (h *AbsenceRequestHandler) CancelForStudent(c *fiber.Ctx) error {
	userID, ok := getAuthUserID(c)
	if !ok {
		return absenceUnauthorized(c)
	}
	requestID, err := uuid.Parse(c.Params("requestId"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin phép không hợp lệ.")
	}
	out, svcErr := h.svc.CancelForStudent(c.Context(), userID, requestID)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}
