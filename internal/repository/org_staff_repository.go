package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// ErrOrgStaffDuplicate: người này đã có hồ sơ nhân sự trong tổ chức (unique org + user).
var ErrOrgStaffDuplicate = errors.New("org staff profile already exists")

// OrgStaffRow: hồ sơ nhân sự kèm thông tin tài khoản để hiển thị.
type OrgStaffRow struct {
	model.OrgStaffProfile
	FullName  string
	UserName  string
	Email     string
	AvatarURL *string
}

const orgStaffSelect = `org_staff_profiles.*, COALESCE(NULLIF(u.full_name, ''), u.user_name) AS full_name,
	u.user_name AS user_name, u.email AS email, u.avatar_url AS avatar_url`

// OrgStaffRepository: org_staff_profiles. Mọi hàm đọc/ghi theo id đều kèm organization_id: id của tổ chức khác không bao giờ
// trúng (không rò dữ liệu chéo tổ chức).
type OrgStaffRepository struct{ db *gorm.DB }

func NewOrgStaffRepository(db *gorm.DB) *OrgStaffRepository { return &OrgStaffRepository{db: db} }

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (r *OrgStaffRepository) Create(ctx context.Context, p *model.OrgStaffProfile) error {
	if err := r.db.WithContext(ctx).Create(p).Error; err != nil {
		if isUniqueViolation(err) {
			return ErrOrgStaffDuplicate
		}
		return err
	}
	return nil
}

// Get: nil khi không có hồ sơ với id này TRONG tổ chức.
func (r *OrgStaffRepository) Get(ctx context.Context, orgID, id uuid.UUID) (*model.OrgStaffProfile, error) {
	var p model.OrgStaffProfile
	err := r.db.WithContext(ctx).Where("organization_id = ? AND id = ?", orgID, id).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &p, err
}

func (r *OrgStaffRepository) GetByUser(ctx context.Context, orgID, userID uuid.UUID) (*model.OrgStaffProfile, error) {
	var p model.OrgStaffProfile
	err := r.db.WithContext(ctx).Where("organization_id = ? AND user_id = ?", orgID, userID).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	return &p, err
}

func (r *OrgStaffRepository) Save(ctx context.Context, p *model.OrgStaffProfile) error {
	return r.db.WithContext(ctx).Save(p).Error
}

// ContractCount: số hợp đồng của hồ sơ (chặn xoá hồ sơ còn hợp đồng).
func (r *OrgStaffRepository) ContractCount(ctx context.Context, staffID uuid.UUID) (int64, error) {
	var n int64
	err := r.db.WithContext(ctx).Model(&model.OrgContract{}).Where("staff_profile_id = ?", staffID).Count(&n).Error
	return n, err
}

func (r *OrgStaffRepository) Delete(ctx context.Context, orgID, id uuid.UUID) error {
	return r.db.WithContext(ctx).Where("organization_id = ? AND id = ?", orgID, id).Delete(&model.OrgStaffProfile{}).Error
}

// GetRow: một hồ sơ kèm tên/email; nil khi không có.
func (r *OrgStaffRepository) GetRow(ctx context.Context, orgID, id uuid.UUID) (*OrgStaffRow, error) {
	var rows []OrgStaffRow
	err := r.db.WithContext(ctx).Table("org_staff_profiles").Select(orgStaffSelect).
		Joins("JOIN users u ON u.id = org_staff_profiles.user_id").
		Where("org_staff_profiles.organization_id = ? AND org_staff_profiles.id = ?", orgID, id).Limit(1).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// List: hồ sơ của tổ chức, lọc theo trạng thái / bộ môn / từ khoá (tên, email, chức danh), mới vào trước.
func (r *OrgStaffRepository) List(ctx context.Context, orgID uuid.UUID, status, department, keyword string, page, pageSize int) ([]OrgStaffRow, int64, error) {
	q := r.db.WithContext(ctx).Table("org_staff_profiles").
		Joins("JOIN users u ON u.id = org_staff_profiles.user_id").
		Where("org_staff_profiles.organization_id = ?", orgID)
	if status != "" {
		q = q.Where("org_staff_profiles.status = ?", status)
	}
	if department != "" {
		q = q.Where("org_staff_profiles.department = ?", department)
	}
	q = utils.ApplyKeywordSearch(q, keyword, "u.full_name", "u.user_name", "u.email", "org_staff_profiles.title")
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []OrgStaffRow
	err := utils.ApplyPagination(q.Select(orgStaffSelect), page, pageSize).
		Order("org_staff_profiles.created_at DESC, org_staff_profiles.id").Scan(&rows).Error
	return rows, total, err
}
