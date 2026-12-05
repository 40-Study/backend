package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// AuditLogFilter là bộ lọc ĐÃ PARSE của GET /admin/audit-logs (service lo parse + kiểm tra).
// Page/PageSize đã được service chặn trong khoảng hợp lệ; chuỗi rỗng / nil = không lọc.
type AuditLogFilter struct {
	Page, PageSize int
	Action         string
	ActorID        *uuid.UUID
	TargetType     string
	TargetID       string
	From, To       *time.Time // khoảng đóng [From, To] trên created_at
	// OrganizationID (GD0 B0c): chỉ dòng của tổ chức này. Do server ép theo URL đã phân quyền
	// (GET /organizations/:organization_id/audit-logs), client không đặt được.
	OrganizationID *uuid.UUID
}

// AuditLogRow = dòng nhật ký + tên/email người thực hiện JOIN từ users (nil khi không còn user).
type AuditLogRow struct {
	model.AuditLog
	ActorName  *string
	ActorEmail *string
}

type AuditLogRepositoryInterface interface {
	Create(ctx context.Context, log *model.AuditLog) error
	List(ctx context.Context, f AuditLogFilter) ([]AuditLogRow, int64, error)
	// TargetName (QA5-A02, contract C4): tên người đọc được của đối tượng đích, kể cả đã xoá mềm; "" khi loại đối
	// tượng chưa có tên (hoặc không tìm thấy).
	TargetName(ctx context.Context, targetType string, id uuid.UUID) (string, error)
	// OrgMemberIDs (GD0 B0c): những id trong userIDs đang hoặc ĐÃ TỪNG có bản gán vai trò trong tổ chức orgID (mọi trạng
	// thái, kể cả đã xoá mềm; bản gán đã mất thì dựa vào dòng nhật ký gán của tổ chức). Nhật ký tổ chức chỉ hiện tên/email
	// của những người này.
	OrgMemberIDs(ctx context.Context, orgID uuid.UUID, userIDs []uuid.UUID) ([]uuid.UUID, error)
}

// auditTargetNameSQL: loại đối tượng -> truy vấn tên theo id. Chuỗi cố định trong mã (không bao giờ từ input);
// SQL thô nên KHÔNG bị lọc xoá mềm: dòng nhật ký "xoá" vẫn tra được tên đối tượng vừa xoá.
var auditTargetNameSQL = map[string]string{
	"category":     "SELECT name FROM categories WHERE id = ?",
	"tag":          "SELECT name FROM tags WHERE id = ?",
	"system_role":  "SELECT name FROM system_roles WHERE id = ?",
	"org_role":     "SELECT name FROM roles WHERE id = ?",
	"permission":   "SELECT name FROM permissions WHERE id = ?",
	"voucher":      "SELECT COALESCE(NULLIF(name, ''), code) FROM vouchers WHERE id = ?",
	"course":       "SELECT title FROM courses WHERE id = ?",
	"contest":      "SELECT title FROM contests WHERE id = ?",
	"organization": "SELECT name FROM organizations WHERE id = ?",
	"class":        "SELECT name FROM classes WHERE id = ?",
	"report":       "SELECT 'Báo cáo của ' || COALESCE(NULLIF(u.full_name, ''), u.user_name) FROM reports r JOIN users u ON u.id = r.reporter_id WHERE r.id = ?",
	"order":        "SELECT order_number FROM orders WHERE id = ?",
	// QA6-A10: yêu cầu rút tiền (bảng instructor_payouts) gọi bằng tên giảng viên rút, cùng kiểu với "report".
	"withdrawal": "SELECT 'Yêu cầu rút tiền của ' || COALESCE(NULLIF(u.full_name, ''), u.user_name) FROM instructor_payouts p JOIN users u ON u.id = p.instructor_id WHERE p.id = ?",
	"user":       "SELECT COALESCE(NULLIF(full_name, ''), user_name) FROM users WHERE id = ?",
	// GD1 B1d: chi nhánh / phòng của tổ chức.
	"org_branch": "SELECT name FROM org_branches WHERE id = ?",
	"org_room":   "SELECT name FROM org_rooms WHERE id = ?",
	// GD2 B2b: đơn xin nghỉ của giảng viên, gọi bằng tên giảng viên xin nghỉ.
	"teacher_leave_request": "SELECT 'Đơn xin nghỉ của ' || COALESCE(NULLIF(u.full_name, ''), u.user_name) FROM teacher_leave_requests l JOIN users u ON u.id = l.teacher_id WHERE l.id = ?",
}

func (r *AuditLogRepository) TargetName(ctx context.Context, targetType string, id uuid.UUID) (string, error) {
	query, ok := auditTargetNameSQL[targetType]
	if !ok {
		return "", nil
	}
	var names []string
	if err := r.db.WithContext(ctx).Raw(query, id).Scan(&names).Error; err != nil {
		return "", err
	}
	if len(names) == 0 {
		return "", nil
	}
	return names[0], nil
}

func (r *AuditLogRepository) OrgMemberIDs(ctx context.Context, orgID uuid.UUID, userIDs []uuid.UUID) ([]uuid.UUID, error) {
	out := []uuid.UUID{}
	if len(userIDs) == 0 {
		return out, nil
	}
	idStrs := make([]string, len(userIDs))
	for i, id := range userIDs {
		idStrs[i] = id.String()
	}
	// Bản gán có thể đã mất (xoá cứng vai trò kéo theo bản gán), nên "đã từng" còn tính cả người là đối tượng của một dòng
	// nhật ký gán vai trò THÀNH CÔNG trong chính tổ chức này (dòng nhật ký chỉ ghi khi gán thành công).
	err := r.db.WithContext(ctx).Raw(`
		SELECT user_id FROM user_organization_roles WHERE organization_id = ? AND user_id IN ?
		UNION
		SELECT CAST(target_id AS uuid) FROM audit_logs
		WHERE organization_id = ? AND action = ? AND target_type = 'user' AND target_id IN ?`,
		orgID, userIDs, orgID, model.AuditActionUserOrgRoleAssign, idStrs).
		Scan(&out).Error
	return out, err
}

type AuditLogRepository struct {
	db *gorm.DB
}

func NewAuditLogRepository(db *gorm.DB) *AuditLogRepository {
	return &AuditLogRepository{db: db}
}

func (r *AuditLogRepository) Create(ctx context.Context, log *model.AuditLog) error {
	if log.ID == uuid.Nil {
		log.ID = uuid.New()
	}
	return r.db.WithContext(ctx).Create(log).Error
}

// List: LEFT JOIN users để lấy tên/email (dòng vẫn hiện khi user không còn), sắp xếp mới nhất
// trước, id DESC làm tie-break để phân trang ổn định khi nhiều dòng cùng created_at.
func (r *AuditLogRepository) List(ctx context.Context, f AuditLogFilter) ([]AuditLogRow, int64, error) {
	q := r.db.WithContext(ctx).Table("audit_logs AS a")
	if f.OrganizationID != nil {
		q = q.Where("a.organization_id = ?", *f.OrganizationID)
	}
	if f.Action != "" {
		q = q.Where("a.action = ?", f.Action)
	}
	if f.ActorID != nil {
		q = q.Where("a.actor_id = ?", *f.ActorID)
	}
	if f.TargetType != "" {
		q = q.Where("a.target_type = ?", f.TargetType)
	}
	if f.TargetID != "" {
		q = q.Where("a.target_id = ?", f.TargetID)
	}
	if f.From != nil {
		q = q.Where("a.created_at >= ?", *f.From)
	}
	if f.To != nil {
		q = q.Where("a.created_at <= ?", *f.To)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	rows := []AuditLogRow{}
	err := q.
		Select(`a.*, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS actor_name, u.email AS actor_email`).
		Joins("LEFT JOIN users u ON u.id = a.actor_id").
		Order("a.created_at DESC, a.id DESC").
		Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).
		Scan(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
