package dto

import (
	"time"

	"github.com/google/uuid"
)

// Contract C2 (plans/261008-qa-followup-features/contract.md): admin audit log.
// Chỉ là kiểu dữ liệu — đổi json tag = đổi contract, phải sửa contract.md trước.

// AuditActorDTO — người thực hiện hành động; null trong AuditLogItemDTO khi hành động không có actor.
// ID null chỉ ở nhật ký tổ chức khi người thực hiện ở ngoài tổ chức (GD0 B0d, actor_masked).
type AuditActorDTO struct {
	ID    *uuid.UUID `json:"id"`
	Name  string     `json:"name"`
	Email string     `json:"email"`
}

// AuditLogItemDTO — một dòng nhật ký. actor/target_id/ip/metadata là null (KHÔNG omitempty) khi vắng.
type AuditLogItemDTO struct {
	ID         uuid.UUID      `json:"id"`
	CreatedAt  time.Time      `json:"created_at"`
	Actor      *AuditActorDTO `json:"actor"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type"`
	TargetID   *string        `json:"target_id"`
	StatusCode int            `json:"status_code"`
	IP         *string        `json:"ip"`
	Metadata   map[string]any `json:"metadata"`
	// ActorMasked / TargetMasked (GD0 B0d): chỉ nhật ký tổ chức đặt; true = người thực hiện / người dùng là đối tượng ở
	// ngoài tổ chức nên thông tin đã bị che (web hiện "người ngoài tổ chức"). Nhật ký admin không bao giờ có hai khoá này.
	ActorMasked  bool `json:"actor_masked,omitempty"`
	TargetMasked bool `json:"target_masked,omitempty"`
}

// AuditLogListDTO — GET /api/admin/audit-logs. items luôn là mảng (xem NewAuditLogListDTO).
type AuditLogListDTO struct {
	Items    []AuditLogItemDTO `json:"items"`
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
}

// NewAuditLogListDTO bảo đảm items mã hoá thành [] (không phải null) khi rỗng.
func NewAuditLogListDTO(items []AuditLogItemDTO, total int64, page, pageSize int) AuditLogListDTO {
	if items == nil {
		items = []AuditLogItemDTO{}
	}
	return AuditLogListDTO{Items: items, Total: total, Page: page, PageSize: pageSize}
}

// AuditLogFilterDTO — query string của GET /api/admin/audit-logs. page < 1 được đưa về 1, page_size < 1 về 20 và
// page_size > 100 về 100 (clamp, không 400, như mọi danh sách khác); from/to là RFC3339 hoặc YYYY-MM-DD; action
// phải là một mã trong model.AuditActions (parse + lỗi 400 INVALID_FILTER thuộc service, không phải DTO).
type AuditLogFilterDTO struct {
	Page       int    `query:"page"`
	PageSize   int    `query:"page_size"`
	Action     string `query:"action"`
	ActorID    string `query:"actor_id"`
	TargetType string `query:"target_type"`
	TargetID   string `query:"target_id"`
	From       string `query:"from"`
	To         string `query:"to"`
}
