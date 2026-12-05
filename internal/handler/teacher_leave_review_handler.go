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

// List GET /leave-requests?class_id=&organization_id=&teacher_id=&status=&from=&to=&page=&page_size=
func (h *TeacherLeaveReviewHandler) List(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	q := dto.TeacherLeaveReviewQuery{Status: c.Query("status"), From: c.Query("from"), To: c.Query("to"),
		Page: c.QueryInt("page", 1), PageSize: c.QueryInt("page_size", 20)}
	for _, p := range []struct {
		key, msg string
		dst      **uuid.UUID
		allowNil bool // class_id = UUID rỗng: giữ hành vi cũ (tới service, 404), không đổi sang 400
	}{
		{"class_id", "ID lớp học không hợp lệ.", &q.ClassID, true},
		{"organization_id", "ID tổ chức không hợp lệ.", &q.OrganizationID, false},
		{"teacher_id", "ID giảng viên không hợp lệ.", &q.TeacherID, false},
	} {
		if raw := c.Query(p.key); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil || (id == uuid.Nil && !p.allowNil) {
				return invalidIDResponse(c, p.msg)
			}
			*p.dst = &id
		}
	}
	out, err := h.svc.List(c.Context(), userID, isAdminActor(c, h.permChecker, userID), q)
	if err != nil {
		return RespondServiceError(c, err, internalErrorMessage)
	}
	return parentSuccess(c, out)
}

// tagLeaveAudit: quyết định trên lớp của tổ chức ghi nhật ký gắn tổ chức đó (nhật ký tổ chức thấy được); admin hệ thống quyết
// định trên lớp cá nhân vẫn ghi (hành động quản trị). Giảng viên chủ lớp/giảng viên chính duyệt đơn của lớp CÁ NHÂN không
// phải hành động quản trị nên không ghi. Tổ chức lấy từ chính lớp của đơn, sau khi service đã phân quyền.
func tagLeaveAudit(c *fiber.Ctx, out *dto.TeacherLeaveRequestDTO, isAdmin bool) {
	if out == nil {
		return
	}
	meta := map[string]any{"class_id": out.ClassID.String(), "session_id": out.SessionID.String(), "teacher_id": out.TeacherID.String()}
	if out.SubstituteTeacherID != nil {
		meta["substitute_teacher_id"] = out.SubstituteTeacherID.String()
	}
	middleware.SetAuditMeta(c, meta)
	if out.OrganizationID == nil || *out.OrganizationID == uuid.Nil {
		if !isAdmin {
			middleware.SkipAudit(c)
		}
		return
	}
	middleware.SetAuditOrganization(c, *out.OrganizationID)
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

// SubstituteCandidates GET /leave-requests/:requestId/substitute-candidates?keyword= — ô chọn người dạy thay khi duyệt.
func (h *TeacherLeaveReviewHandler) SubstituteCandidates(c *fiber.Ctx) error {
	userID, ok := leaveRequestUser(c)
	if !ok {
		return nil
	}
	requestID, err := uuid.Parse(c.Params("requestId"))
	if err != nil {
		return invalidIDResponse(c, "ID đơn xin nghỉ không hợp lệ.")
	}
	out, svcErr := h.svc.SubstituteCandidates(c.Context(), userID, isAdminActor(c, h.permChecker, userID), requestID, c.Query("keyword"))
	if svcErr != nil {
		return RespondServiceError(c, svcErr, internalErrorMessage)
	}
	return parentSuccess(c, fiber.Map{"items": out})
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
	tagLeaveAudit(c, out, isAdmin)
	return parentSuccess(c, out)
}
