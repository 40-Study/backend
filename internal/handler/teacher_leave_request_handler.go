package handler

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/service"
	"study.com/v1/internal/utils"
)

// TeacherLeaveRequestHandler — đơn xin nghỉ của giảng viên: /me/leave-requests (chỉ đơn của chính người gọi).
type TeacherLeaveRequestHandler struct {
	svc service.TeacherLeaveRequestServiceInterface
}

func NewTeacherLeaveRequestHandler(svc service.TeacherLeaveRequestServiceInterface) *TeacherLeaveRequestHandler {
	return &TeacherLeaveRequestHandler{svc: svc}
}

func leaveRequestUser(c *fiber.Ctx) (uuid.UUID, bool) {
	userID, ok := getAuthUserID(c)
	if !ok {
		_ = c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"code": "ERR_UNAUTHORIZED", "message": "Vui lòng đăng nhập để tiếp tục."})
	}
	return userID, ok
}

// Create POST /me/leave-requests
func (h *TeacherLeaveRequestHandler) Create(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	var req dto.CreateTeacherLeaveRequestDTO
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"code": "ERR_INVALID_REQUEST", "message": "Dữ liệu gửi lên không hợp lệ."})
	}
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return absenceValidationFailed(c, errs)
	}
	out, err := h.svc.Create(c.Context(), userID, req)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"message": "success", "data": out})
}

// List GET /me/leave-requests?status=&page=&page_size=
func (h *TeacherLeaveRequestHandler) List(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	out, err := h.svc.List(c.Context(), userID, c.Query("status"), c.QueryInt("page", 1), c.QueryInt("page_size", 20))
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// Get GET /me/leave-requests/:id
func (h *TeacherLeaveRequestHandler) Get(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin nghỉ không hợp lệ.")
	}
	out, svcErr := h.svc.Get(c.Context(), userID, id)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// Cancel POST /me/leave-requests/:id/cancel — rút đơn còn chờ duyệt.
func (h *TeacherLeaveRequestHandler) Cancel(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin nghỉ không hợp lệ.")
	}
	out, svcErr := h.svc.Cancel(c.Context(), userID, id)
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, out)
}
