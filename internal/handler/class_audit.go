package handler

// class_audit.go: nhật ký của thao tác trên lớp. Chỉ lớp thuộc một tổ chức mới được ghi (nhật ký tổ chức, gắn organization_id
// của lớp); lớp cá nhân của giảng viên không phải hành động quản trị nên bỏ qua. Route gắn middleware.Audit; handler chỉ chỉnh
// dòng nhật ký sau khi thao tác đã thành công.

import (
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/middleware"
)

// auditClassResult gắn tổ chức / đối tượng cho dòng nhật ký từ lớp đã biết (kết quả tạo, sửa lớp). Lớp cá nhân: bỏ qua nhật ký.
func auditClassResult(c *fiber.Ctx, class *dto.ClassResponseDTO, meta map[string]any) {
	if !middleware.AuditRecording(c) {
		return
	}
	if class == nil || class.OrganizationID == nil || *class.OrganizationID == uuid.Nil {
		middleware.SkipAudit(c)
		return
	}
	middleware.SetAuditOrganization(c, *class.OrganizationID)
	middleware.SetAuditTarget(c, class.ID.String())
	middleware.SetAuditMeta(c, meta)
}

// auditClassByID như auditClassResult nhưng tra lớp theo id (ghi danh, gán giảng viên: kết quả không mang tổ chức). Chỉ tra khi
// route có nhật ký để ghi, nên handler không có middleware Audit không tốn thêm truy vấn.
func (h *ClassHandler) auditClassByID(c *fiber.Ctx, classID, actorID uuid.UUID, meta map[string]any) {
	if !middleware.AuditRecording(c) {
		return
	}
	class, err := h.service.GetClassByID(c.Context(), classID, actorID, isAdminActor(c, h.permChecker, actorID))
	if err != nil {
		middleware.SkipAudit(c)
		return
	}
	auditClassResult(c, class, meta)
}

// isActivation: PUT này đưa lớp từ trạng thái khác sang active (chỉ tra lớp khi route có nhật ký để ghi).
func (h *ClassHandler) isActivation(c *fiber.Ctx, classID, actorID uuid.UUID, req dto.UpdateClassDTO) bool {
	if !middleware.AuditRecording(c) || req.Status == nil || *req.Status != "active" {
		return false
	}
	current, err := h.service.GetClassByID(c.Context(), classID, actorID, isAdminActor(c, h.permChecker, actorID))
	return err == nil && current != nil && current.Status != "active"
}
