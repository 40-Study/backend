package repository

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// OrgContractRow: hợp đồng kèm chủ hồ sơ để hiển thị.
type OrgContractRow struct {
	model.OrgContract
	UserID    uuid.UUID
	StaffName string
}

const orgContractSelect = `org_contracts.*, p.user_id AS user_id, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS staff_name`

// OrgContractFilter: bộ lọc danh sách hợp đồng. Today là ngày hiện tại (giờ VN) để mốc "sắp hết hạn" tính ở một chỗ.
type OrgContractFilter struct {
	StaffProfileID *uuid.UUID
	UserID         *uuid.UUID // chỉ hợp đồng của hồ sơ thuộc người này (xem hợp đồng của chính mình)
	Status         string
	ContractType   string
	Expiry         string // "expiring_soon" | "expired" | ""
	Today          time.Time
	WindowDays     int
	Page, PageSize int
}

// OrgContractRepository: org_contracts, mọi truy cập theo id kèm organization_id.
type OrgContractRepository struct{ db *gorm.DB }

func NewOrgContractRepository(db *gorm.DB) *OrgContractRepository {
	return &OrgContractRepository{db: db}
}

func (r *OrgContractRepository) Create(ctx context.Context, c *model.OrgContract) error {
	return r.db.WithContext(ctx).Create(c).Error
}

func (r *OrgContractRepository) Save(ctx context.Context, c *model.OrgContract) error {
	return r.db.WithContext(ctx).Save(c).Error
}

func (r *OrgContractRepository) Get(ctx context.Context, orgID, id uuid.UUID) (*model.OrgContract, error) {
	var c model.OrgContract
	err := r.db.WithContext(ctx).Where("organization_id = ? AND id = ?", orgID, id).First(&c).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &c, err
}

func (r *OrgContractRepository) Delete(ctx context.Context, orgID, id uuid.UUID) error {
	return r.db.WithContext(ctx).Where("organization_id = ? AND id = ?", orgID, id).Delete(&model.OrgContract{}).Error
}

func (r *OrgContractRepository) base(ctx context.Context, orgID uuid.UUID) *gorm.DB {
	return r.db.WithContext(ctx).Table("org_contracts").
		Joins("JOIN org_staff_profiles p ON p.id = org_contracts.staff_profile_id").
		Joins("JOIN users u ON u.id = p.user_id").
		Where("org_contracts.organization_id = ?", orgID)
}

// GetRow: một hợp đồng kèm chủ hồ sơ; nil khi không có trong tổ chức.
func (r *OrgContractRepository) GetRow(ctx context.Context, orgID, id uuid.UUID) (*OrgContractRow, error) {
	var rows []OrgContractRow
	err := r.base(ctx, orgID).Select(orgContractSelect).Where("org_contracts.id = ?", id).Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// List: hợp đồng sắp hết hạn lên đầu khi lọc expiring_soon (end_date tăng dần), còn lại mới nhất trước.
func (r *OrgContractRepository) List(ctx context.Context, orgID uuid.UUID, f OrgContractFilter) ([]OrgContractRow, int64, error) {
	q := r.base(ctx, orgID)
	if f.StaffProfileID != nil {
		q = q.Where("org_contracts.staff_profile_id = ?", *f.StaffProfileID)
	}
	if f.UserID != nil {
		q = q.Where("p.user_id = ?", *f.UserID)
	}
	if f.Status != "" {
		q = q.Where("org_contracts.status = ?", f.Status)
	}
	if f.ContractType != "" {
		q = q.Where("org_contracts.contract_type = ?", f.ContractType)
	}
	order := "org_contracts.created_at DESC, org_contracts.id"
	switch f.Expiry {
	case "expiring_soon":
		q = expiringSoonScope(q, f.Today, f.WindowDays)
		order = "org_contracts.end_date ASC, org_contracts.id"
	case "expired":
		q = q.Where("org_contracts.status = ? AND org_contracts.end_date < ?", model.OrgContractActive, f.Today)
		order = "org_contracts.end_date DESC, org_contracts.id"
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []OrgContractRow
	err := utils.ApplyPagination(q.Select(orgContractSelect), f.Page, f.PageSize).Order(order).Scan(&rows).Error
	return rows, total, err
}

func expiringSoonScope(q *gorm.DB, today time.Time, windowDays int) *gorm.DB {
	return q.Where("org_contracts.status = ? AND org_contracts.end_date >= ? AND org_contracts.end_date <= ?",
		model.OrgContractActive, today, today.AddDate(0, 0, windowDays))
}

// Summary: số hợp đồng đang hiệu lực / sắp hết hạn / đã quá hạn mà chưa chấm dứt.
func (r *OrgContractRepository) Summary(ctx context.Context, orgID uuid.UUID, today time.Time, windowDays int) (active, expiringSoon, expired int64, err error) {
	count := func(scope func(*gorm.DB) *gorm.DB) (n int64, err error) {
		q := r.db.WithContext(ctx).Model(&model.OrgContract{}).Where("org_contracts.organization_id = ?", orgID)
		err = scope(q).Count(&n).Error
		return n, err
	}
	if active, err = count(func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ? AND (end_date IS NULL OR end_date >= ?)", model.OrgContractActive, today)
	}); err != nil {
		return
	}
	if expiringSoon, err = count(func(q *gorm.DB) *gorm.DB { return expiringSoonScope(q, today, windowDays) }); err != nil {
		return
	}
	expired, err = count(func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ? AND end_date < ?", model.OrgContractActive, today)
	})
	return
}
