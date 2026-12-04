package repository

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

// ErrLastOrgOwner: thao tác sẽ để một tổ chức còn sống không còn chủ tổ chức nào (GD0). Service đổi thành 409 LAST_ORG_OWNER.
var ErrLastOrgOwner = errors.New("last active owner of a live organization")

// activeOrgOwnersSQL: bản gán ORG_OWNER đang hiệu lực của một tổ chức: gán active, chưa xoá, vai tên ORG_OWNER còn sống,
// người dùng còn hoạt động (tài khoản đã tự xoá/khoá không quản lý được tổ chức).
const activeOrgOwnersSQL = `SELECT uor.id, uor.user_id FROM user_organization_roles uor
JOIN roles r ON r.id = uor.role_id AND r.deleted_at IS NULL AND upper(btrim(r.name)) = 'ORG_OWNER'
JOIN users u ON u.id = uor.user_id AND u.deleted_at IS NULL AND u.is_active
WHERE uor.organization_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL`

type orgOwnerRow struct {
	ID     uuid.UUID
	UserID uuid.UUID
}

// RevokeGuardingLastOwner thu hồi (status inactive) bản gán id. Nếu đó là bản gán ORG_OWNER đang hiệu lực cuối cùng của một
// tổ chức còn sống thì không đổi gì và trả ErrLastOrgOwner. Khoá các dòng chủ tổ chức (FOR UPDATE) trong cùng transaction
// nên hai lượt thu hồi song song không cùng lọt qua và để tổ chức không còn chủ.
func (r *UserOrganizationRoleRepository) RevokeGuardingLastOwner(ctx context.Context, id uuid.UUID, revokedBy *uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var uor model.UserOrganizationRole
		if err := tx.Where("id = ?", id).First(&uor).Error; err != nil {
			return err
		}
		var live int64
		if err := tx.Model(&model.Organization{}).Where("id = ?", uor.OrganizationID).Count(&live).Error; err != nil {
			return err
		}
		if live > 0 {
			var owners []orgOwnerRow
			if err := tx.Raw(activeOrgOwnersSQL+" FOR UPDATE OF uor", uor.OrganizationID).Scan(&owners).Error; err != nil {
				return err
			}
			isOwnerRow, others := false, 0
			for _, o := range owners {
				if o.ID == id {
					isOwnerRow = true
				} else {
					others++
				}
			}
			if isOwnerRow && others == 0 {
				return ErrLastOrgOwner
			}
		}
		return (&UserOrganizationRoleRepository{db: tx}).UpdateStatus(ctx, id, model.UserOrgRoleStatusInactive, revokedBy)
	})
}

// SoleOwnedLiveOrganizations: các tổ chức còn sống mà userID là chủ tổ chức đang hiệu lực DUY NHẤT.
func (r *UserOrganizationRoleRepository) SoleOwnedLiveOrganizations(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`SELECT o.id FROM organizations o
WHERE o.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM (`+activeOrgOwnersSQL+`) mine WHERE mine.user_id = ?)
  AND NOT EXISTS (SELECT 1 FROM (`+activeOrgOwnersSQL+`) other WHERE other.user_id <> ?)`,
		gorm.Expr("o.id"), userID, gorm.Expr("o.id"), userID).Scan(&ids).Error
	return ids, err
}
