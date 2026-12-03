package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// TeacherLeaveReviewHandler — phía người duyệt đơn xin nghỉ của giảng viên: /leave-requests (cùng dáng /absence-requests).
// Quyền chi tiết (chủ lớp, giảng viên chính, quản trị tổ chức, admin; không tự duyệt) kiểm ở service.
type TeacherLeaveReviewHandler struct {
	svc         service.TeacherLeaveReviewServiceInterface
	permChecker *middleware.PermissionChecker
}

func NewTeacherLeaveReviewHandler(svc service.TeacherLeaveReviewServiceInterface, permChecker *middleware.PermissionChecker) *TeacherLeaveReviewHandler {
	return &TeacherLeaveReviewHandler{svc: svc, permChecker: permChecker}
}

// List GET /leave-requests?class_id=&status=&page=&page_size=
func (h *TeacherLeaveReviewHandler) List(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	var classID *uuid.UUID
	if raw := c.Query("class_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return invalidIDResponse(c, "ID lớp học không hợp lệ.")
		}
		classID = &id
	}
	out, err := h.svc.List(c.Context(), userID, isAdminActor(c, h.permChecker, userID), classID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// Get GET /leave-requests/:requestId
func (h *TeacherLeaveReviewHandler) Get(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	requestID, err := uuid.Parse(c.Params("requestId"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin nghỉ không hợp lệ.")
	}
	out, svcErr := h.svc.Get(c.Context(), userID, isAdminActor(c, h.permChecker, userID), requestID)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// Approve POST /leave-requests/:requestId/approve — body (tuỳ chọn): {substitute_teacher_id, note}.
func (h *TeacherLeaveReviewHandler) Approve(c *fiber.Ctx) error { return h.review(c, true) }

// Reject POST /leave-requests/:requestId/reject — body: {note} (lý do, bắt buộc).
func (h *TeacherLeaveReviewHandler) Reject(c *fiber.Ctx) error { return h.review(c, false) }

func (h *TeacherLeaveReviewHandler) review(c *fiber.Ctx, approve bool) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	requestID, err := uuid.Parse(c.Params("requestId"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin nghỉ không hợp lệ.")
	}
	var req dto.ReviewTeacherLeaveRequestDTO
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&req); err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
		}
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return absenceValidationFailed(c, errs)
	}
	isAdmin := isAdminActor(c, h.permChecker, userID)
	var out *dto.TeacherLeaveRequestDTO
	if approve {
		out, err = h.svc.Approve(c.Context(), userID, isAdmin, requestID, req)
	} else {
		out, err = h.svc.Reject(c.Context(), userID, isAdmin, requestID, req.Note)
	}
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}
