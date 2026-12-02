package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/model"
)

// CourseOfLockedPartnerSQL — điều kiện (trên bảng courses, không alias) "giảng viên chủ khoá đang hết hạn phí sàn".
// Cửa hàng ẩn các khoá này (đã chốt: đối tác hết hạn thì ẩn khoá khỏi cửa hàng); dùng now() của DB nên không cần job.
const CourseOfLockedPartnerSQL = `EXISTS (SELECT 1 FROM platform_subscriptions ps
	WHERE ps.owner_type = 'TEACHER' AND ps.owner_id = courses.instructor_id AND ps.paid_until <= now())`

// PlatformFeeRepository — truy vấn bảng phí sàn theo kỳ (platform_fee_tiers, platform_subscriptions,
// platform_fee_invoices) và các truy vấn tra chủ sở hữu (giảng viên / tổ chức) của khoá học, lớp, bài tập.
type PlatformFeeRepository struct {
	db *gorm.DB
}

func NewPlatformFeeRepository(db *gorm.DB) *PlatformFeeRepository {
	return &PlatformFeeRepository{db: db}
}

// DB trả kết nối gốc cho service mở transaction.
func (r *PlatformFeeRepository) DB() *gorm.DB { return r.db }

// ===== Mức phí =====

func (r *PlatformFeeRepository) ListTiers(ctx context.Context, target string, activeOnly bool) ([]model.PlatformFeeTier, error) {
	q := r.db.WithContext(ctx).Model(&model.PlatformFeeTier{})
	if target != "" {
		q = q.Where("target = ?", target)
	}
	if activeOnly {
		q = q.Where("is_active = true")
	}
	var out []model.PlatformFeeTier
	return out, q.Order("target, monthly_price, created_at").Find(&out).Error
}

func (r *PlatformFeeRepository) GetTier(ctx context.Context, id uuid.UUID) (*model.PlatformFeeTier, error) {
	var t model.PlatformFeeTier
	err := r.db.WithContext(ctx).First(&t, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &t, err
}

// CountSubscriptionsByTier: số đăng ký đang gán từng mức (map tier_id -> số đăng ký).
func (r *PlatformFeeRepository) CountSubscriptionsByTier(ctx context.Context) (map[uuid.UUID]int64, error) {
	var rows []struct {
		TierID uuid.UUID
		N      int64
	}
	if err := r.db.WithContext(ctx).Model(&model.PlatformSubscription{}).
		Select("tier_id, count(*) AS n").Group("tier_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]int64, len(rows))
	for _, row := range rows {
		out[row.TierID] = row.N
	}
	return out, nil
}

// ===== Đăng ký =====

func (r *PlatformFeeRepository) GetSubscriptionByOwner(ctx context.Context, ownerType string, ownerID uuid.UUID) (*model.PlatformSubscription, error) {
	var s model.PlatformSubscription
	err := r.db.WithContext(ctx).Preload("Tier", func(db *gorm.DB) *gorm.DB { return db.Unscoped() }).
		First(&s, "owner_type = ? AND owner_id = ?", ownerType, ownerID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &s, err
}

func (r *PlatformFeeRepository) GetSubscription(ctx context.Context, id uuid.UUID) (*model.PlatformSubscription, error) {
	var s model.PlatformSubscription
	err := r.db.WithContext(ctx).Preload("Tier", func(db *gorm.DB) *gorm.DB { return db.Unscoped() }).First(&s, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &s, err
}

// LockSubscriptionTx khoá dòng đăng ký (FOR UPDATE) trong transaction tx.
func LockSubscriptionTx(tx *gorm.DB, id uuid.UUID) (*model.PlatformSubscription, error) {
	var s model.PlatformSubscription
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&s, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &s, nil
}

// LockSubscriptionByOwnerTx khoá dòng đăng ký hiện tại của chủ sở hữu (nil khi chủ không còn đăng ký).
func LockSubscriptionByOwnerTx(tx *gorm.DB, ownerType string, ownerID uuid.UUID) (*model.PlatformSubscription, error) {
	var s model.PlatformSubscription
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&s, "owner_type = ? AND owner_id = ?", ownerType, ownerID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// SubscriptionFilter — bộ lọc danh sách đăng ký của admin.
type SubscriptionFilter struct {
	OwnerType string
	// State: "" (tất cả) | "active" | "expiring" (còn hạn, hết trong WithinDays ngày) | "expired" (đã hết hạn).
	State      string
	WithinDays int
	Now        time.Time
	Page       int
	PageSize   int
}

func (r *PlatformFeeRepository) ListSubscriptions(ctx context.Context, f SubscriptionFilter) ([]model.PlatformSubscription, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.PlatformSubscription{})
	if f.OwnerType != "" {
		q = q.Where("owner_type = ?", f.OwnerType)
	}
	switch f.State {
	case "active":
		q = q.Where("paid_until > ?", f.Now)
	case "expiring":
		q = q.Where("paid_until > ? AND paid_until <= ?", f.Now, f.Now.AddDate(0, 0, f.WithinDays))
	case "expired":
		q = q.Where("paid_until <= ?", f.Now)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []model.PlatformSubscription
	err := q.Preload("Tier", func(db *gorm.DB) *gorm.DB { return db.Unscoped() }).
		Order("paid_until ASC").Offset((f.Page - 1) * f.PageSize).Limit(f.PageSize).Find(&out).Error
	return out, total, err
}

// ListSubscriptionsDue: đăng ký job kỳ còn việc phải làm, lấy thành hai nhóm riêng để đăng ký đã khoá từ lâu không
// chiếm hết lượt của đăng ký sắp hết hạn:
//   - sắp hết hạn: now < paid_until <= horizon (nhắc 30/7/1 ngày, tạo hoá đơn gia hạn);
//   - đã hết hạn nhưng chưa xử lý xong: chưa ghi LOCKED, hoặc chưa báo khoá cho hạn hiện tại.
func (r *PlatformFeeRepository) ListSubscriptionsDue(ctx context.Context, now, horizon time.Time, limit int) ([]model.PlatformSubscription, error) {
	var expiring, expired []model.PlatformSubscription
	base := func() *gorm.DB {
		return r.db.WithContext(ctx).Preload("Tier", func(db *gorm.DB) *gorm.DB { return db.Unscoped() })
	}
	if err := base().Where("paid_until > ? AND paid_until <= ?", now, horizon).Order("paid_until ASC").Limit(limit).Find(&expiring).Error; err != nil {
		return nil, err
	}
	if err := base().Where(`paid_until <= ? AND (status <> ? OR notice_level IS NULL OR notice_level <> 0
		OR notice_paid_until IS NULL OR notice_paid_until <> paid_until)`, now, model.PlatformSubscriptionLocked).
		Order("paid_until ASC").Limit(limit).Find(&expired).Error; err != nil {
		return nil, err
	}
	return append(expiring, expired...), nil
}

// ListLockedButPaid: đăng ký còn ghi LOCKED nhưng đã có hạn mới (vd admin sửa hạn): job đưa về ACTIVE.
func (r *PlatformFeeRepository) ListLockedButPaid(ctx context.Context, now time.Time, limit int) ([]model.PlatformSubscription, error) {
	var out []model.PlatformSubscription
	err := r.db.WithContext(ctx).Where("status = ? AND paid_until > ?", model.PlatformSubscriptionLocked, now).
		Limit(limit).Find(&out).Error
	return out, err
}

// CountPendingInvoices: map subscription_id -> số hoá đơn đang chờ.
func (r *PlatformFeeRepository) CountPendingInvoices(ctx context.Context, subIDs []uuid.UUID) (map[uuid.UUID]int64, error) {
	out := map[uuid.UUID]int64{}
	if len(subIDs) == 0 {
		return out, nil
	}
	var rows []struct {
		SubscriptionID uuid.UUID
		N              int64
	}
	if err := r.db.WithContext(ctx).Model(&model.PlatformFeeInvoice{}).Select("subscription_id, count(*) AS n").
		Where("subscription_id IN ? AND status = ?", subIDs, model.PlatformInvoicePending).
		Group("subscription_id").Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.SubscriptionID] = row.N
	}
	return out, nil
}

// ===== Hoá đơn =====

func (r *PlatformFeeRepository) GetInvoice(ctx context.Context, id uuid.UUID) (*model.PlatformFeeInvoice, error) {
	var inv model.PlatformFeeInvoice
	err := r.db.WithContext(ctx).First(&inv, "id = ?", id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &inv, err
}

func (r *PlatformFeeRepository) ListInvoices(ctx context.Context, subscriptionID *uuid.UUID, status string, page, pageSize int) ([]model.PlatformFeeInvoice, int64, error) {
	q := r.db.WithContext(ctx).Model(&model.PlatformFeeInvoice{})
	if subscriptionID != nil {
		q = q.Where("subscription_id = ?", *subscriptionID)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var out []model.PlatformFeeInvoice
	err := q.Order("created_at DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&out).Error
	return out, total, err
}

// ListPendingInvoicesSince: hoá đơn chưa trả (chờ, hoặc đã huỷ vì đổi mức nhưng đối tác có thể vẫn chuyển khoản) tạo
// sau mốc since, cho job đối chiếu ngân hàng. Hoá đơn chờ trước, rồi cũ nhất trước.
func (r *PlatformFeeRepository) ListPendingInvoicesSince(ctx context.Context, since time.Time, limit int) ([]model.PlatformFeeInvoice, error) {
	var out []model.PlatformFeeInvoice
	err := r.db.WithContext(ctx).
		Where("status IN ? AND created_at > ?", []string{model.PlatformInvoicePending, model.PlatformInvoiceCancelled}, since).
		Order(clause.Expr{SQL: "CASE WHEN status = ? THEN 0 ELSE 1 END, created_at ASC", Vars: []any{model.PlatformInvoicePending}}).
		Limit(limit).Find(&out).Error
	return out, err
}

// ===== Chủ sở hữu =====

// UserDisplayName: họ tên (hoặc tên đăng nhập) của user; "" khi không có.
func (r *PlatformFeeRepository) UserDisplayName(ctx context.Context, id uuid.UUID) string {
	var name *string
	r.db.WithContext(ctx).Raw("SELECT COALESCE(NULLIF(full_name, ''), user_name) FROM users WHERE id = ?", id).Scan(&name)
	if name == nil {
		return ""
	}
	return *name
}

// OrgName: tên tổ chức; "" khi không có.
func (r *PlatformFeeRepository) OrgName(ctx context.Context, id uuid.UUID) string {
	var name *string
	r.db.WithContext(ctx).Raw("SELECT name FROM organizations WHERE id = ? AND deleted_at IS NULL", id).Scan(&name)
	if name == nil {
		return ""
	}
	return *name
}

// OwnerExists: user / tổ chức tồn tại (chưa xoá).
func (r *PlatformFeeRepository) OwnerExists(ctx context.Context, ownerType string, id uuid.UUID) (bool, error) {
	table := "users"
	if ownerType == model.PlatformFeeTargetOrg {
		table = "organizations"
	}
	var n int64
	err := r.db.WithContext(ctx).Table(table).Where("id = ? AND deleted_at IS NULL", id).Count(&n).Error
	return n > 0, err
}

// OrgOwnerUserIDs: các user đang giữ vai ORG_OWNER (đang hoạt động) của tổ chức, để gửi thông báo phí sàn.
func (r *PlatformFeeRepository) OrgOwnerUserIDs(ctx context.Context, orgID uuid.UUID) ([]uuid.UUID, error) {
	var rows []uuidScanRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT DISTINCT uor.user_id AS id FROM user_organization_roles uor
		JOIN roles r ON r.id = uor.role_id
		WHERE uor.organization_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL AND r.deleted_at IS NULL
		  AND r.name = 'ORG_OWNER'`, orgID).Scan(&rows).Error
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		if row.ID != nil {
			ids = append(ids, *row.ID)
		}
	}
	return ids, err
}

// uuidScanRow — đích Scan cho truy vấn một cột uuid: Scan thẳng vào *uuid.UUID (mảng byte) bị driver hiểu sai.
type uuidScanRow struct {
	ID *uuid.UUID `gorm:"column:id"`
}

// CourseInstructor: instructor_id của khoá (nil khi không có khoá).
func (r *PlatformFeeRepository) CourseInstructor(ctx context.Context, courseID uuid.UUID) (*uuid.UUID, error) {
	var row uuidScanRow
	err := r.db.WithContext(ctx).Raw("SELECT instructor_id AS id FROM courses WHERE id = ?", courseID).Scan(&row).Error
	return row.ID, err
}

// ClassOwner: chủ sở hữu tính phí của lớp. Lớp thuộc tổ chức -> tổ chức; lớp cá nhân -> giảng viên chính
// (teacher_classes role primary), không có thì người tạo lớp.
type ClassOwner struct {
	OrganizationID *uuid.UUID
	TeacherID      *uuid.UUID
}

func (r *PlatformFeeRepository) ClassOwner(ctx context.Context, classID uuid.UUID) (*ClassOwner, error) {
	var row ClassOwner
	err := r.db.WithContext(ctx).Raw(`
		SELECT c.organization_id,
		       COALESCE((SELECT tc.teacher_id FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.role = 'primary' LIMIT 1), c.created_by) AS teacher_id
		FROM classes c WHERE c.id = ?`, classID).Scan(&row).Error
	return &row, err
}

// AssignmentClass: lớp của bài tập (class_id, hoặc lớp của phiên live khi bài gắn phiên).
func (r *PlatformFeeRepository) AssignmentClass(ctx context.Context, assignmentID uuid.UUID) (*uuid.UUID, error) {
	var row uuidScanRow
	err := r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(a.class_id, (SELECT ls.class_id FROM livestream_sessions ls WHERE ls.id = a.session_id)) AS id
		FROM assignments a WHERE a.id = ?`, assignmentID).Scan(&row).Error
	return row.ID, err
}

// PlatformFeeOwnerCandidate — một giảng viên / tổ chức để admin chọn khi gán mức phí.
type PlatformFeeOwnerCandidate struct {
	ID    uuid.UUID `json:"id"`
	Name  string    `json:"name"`
	Email string    `json:"email,omitempty"`
}

// SearchOwners: giảng viên (giữ vai hệ thống TEACHER đang hoạt động) hoặc tổ chức (đang hoạt động) khớp q theo tên/email.
func (r *PlatformFeeRepository) SearchOwners(ctx context.Context, ownerType, q string, limit int) ([]PlatformFeeOwnerCandidate, error) {
	like := "%" + q + "%"
	var out []PlatformFeeOwnerCandidate
	if ownerType == model.PlatformFeeTargetOrg {
		err := r.db.WithContext(ctx).Raw(`SELECT id, name FROM organizations
			WHERE deleted_at IS NULL AND (? = '' OR name ILIKE ?) ORDER BY name LIMIT ?`, q, like, limit).Scan(&out).Error
		return out, err
	}
	err := r.db.WithContext(ctx).Raw(`SELECT u.id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS name, u.email FROM users u
		WHERE u.deleted_at IS NULL AND EXISTS (SELECT 1 FROM user_system_roles usr JOIN system_roles sr ON sr.id = usr.system_role_id
			WHERE usr.user_id = u.id AND usr.status = 'active' AND usr.deleted_at IS NULL AND sr.name = 'TEACHER')
		  AND (? = '' OR u.full_name ILIKE ? OR u.user_name ILIKE ? OR u.email ILIKE ?)
		ORDER BY name LIMIT ?`, q, like, like, like, limit).Scan(&out).Error
	return out, err
}

// LivestreamClass: lớp của phiên live (nil khi không có phiên).
func (r *PlatformFeeRepository) LivestreamClass(ctx context.Context, sessionID uuid.UUID) (*uuid.UUID, error) {
	var row uuidScanRow
	err := r.db.WithContext(ctx).Raw("SELECT class_id AS id FROM livestream_sessions WHERE id = ?", sessionID).Scan(&row).Error
	return row.ID, err
}
