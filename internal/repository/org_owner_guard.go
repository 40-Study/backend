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

// lockOrgOwnerRows khoá (FOR UPDATE) mọi bản gán ORG_OWNER active của các tổ chức orgIDs, theo thứ tự id cố định. Mọi thao
// tác có thể làm tổ chức mất chủ (thu hồi vai, xoá tài khoản) đi qua khoá này TRƯỚC khi đếm, nên chúng xếp hàng với nhau.
// Khoá trên dòng gán (không lọc theo users) để tài khoản vừa bị khoá/xoá vẫn nằm trong tập khoá.
func lockOrgOwnerRows(tx *gorm.DB, orgIDs []uuid.UUID) error {
	if len(orgIDs) == 0 {
		return nil
	}
	var ids []uuid.UUID
	return tx.Raw(`SELECT uor.id FROM user_organization_roles uor
JOIN roles r ON r.id = uor.role_id AND upper(btrim(r.name)) = 'ORG_OWNER'
WHERE uor.organization_id IN ? AND uor.status = 'active' AND uor.deleted_at IS NULL
ORDER BY uor.organization_id, uor.id
FOR UPDATE OF uor`, orgIDs).Scan(&ids).Error
}

// activeOrgOwners đọc lại chủ tổ chức đang hiệu lực bằng câu lệnh MỚI sau khi đã giữ khoá (READ COMMITTED: thấy thay đổi
// của transaction vừa nhả khoá, kể cả users.is_active mà FOR UPDATE không kiểm lại).
func activeOrgOwners(tx *gorm.DB, orgID uuid.UUID) ([]orgOwnerRow, error) {
	var owners []orgOwnerRow
	err := tx.Raw(activeOrgOwnersSQL, orgID).Scan(&owners).Error
	return owners, err
}

// RevokeGuardingLastOwner thu hồi (status inactive) bản gán id. Nếu đó là bản gán ORG_OWNER đang hiệu lực cuối cùng của một
// tổ chức còn sống thì không đổi gì và trả ErrLastOrgOwner. Giữ khoá dòng chủ tổ chức (lockOrgOwnerRows) trong cùng
// transaction nên thu hồi / xoá tài khoản song song không cùng lọt qua.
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
			if err := lockOrgOwnerRows(tx, []uuid.UUID{uor.OrganizationID}); err != nil {
				return err
			}
			owners, err := activeOrgOwners(tx, uor.OrganizationID)
			if err != nil {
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

// DeactivateUnlessSoleOwner chạy deactivate(tx) (khoá/xoá tài khoản userID) trong MỘT transaction cùng kiểm "không phải chủ
// duy nhất của tổ chức còn sống nào": khoá dòng chủ của các tổ chức user đang làm chủ (lockOrgOwnerRows, cùng thứ tự khoá
// với RevokeGuardingLastOwner), đếm lại, còn tổ chức chỉ có mình user thì không làm gì và trả ErrLastOrgOwner. Hai chủ cùng
// xoá tài khoản, hoặc xoá tài khoản song song gỡ vai chủ còn lại, xếp hàng nên tổ chức luôn còn ít nhất một chủ.
func (r *UserOrganizationRoleRepository) DeactivateUnlessSoleOwner(ctx context.Context, userID uuid.UUID, deactivate func(tx *gorm.DB) error) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// GD0 B0d (review M1): khoá dòng users TRƯỚC khi tính danh sách tổ chức. Chuyển quyền sở hữu khoá (chia sẻ) dòng users
		// của người chuyển và người nhận trước khi khoá dòng chủ, nên xoá tài khoản người nhận và chuyển quyền cho người đó
		// xếp hàng: xoá chạy sau thì thấy người đó đã là chủ duy nhất (chặn), chạy trước thì chuyển quyền thấy tài khoản đã khoá.
		var locked []uuid.UUID
		if err := tx.Raw(`SELECT id FROM users WHERE id = ? FOR UPDATE`, userID).Scan(&locked).Error; err != nil {
			return err
		}
		var orgIDs []uuid.UUID
		if err := tx.Raw(`SELECT DISTINCT uor.organization_id FROM user_organization_roles uor
JOIN roles r ON r.id = uor.role_id AND upper(btrim(r.name)) = 'ORG_OWNER'
JOIN organizations o ON o.id = uor.organization_id AND o.deleted_at IS NULL
WHERE uor.user_id = ? AND uor.status = 'active' AND uor.deleted_at IS NULL
ORDER BY uor.organization_id`, userID).Scan(&orgIDs).Error; err != nil {
			return err
		}
		if err := lockOrgOwnerRows(tx, orgIDs); err != nil {
			return err
		}
		for _, orgID := range orgIDs {
			owners, err := activeOrgOwners(tx, orgID)
			if err != nil {
				return err
			}
			mine, others := false, 0
			for _, o := range owners {
				if o.UserID == userID {
					mine = true
				} else {
					others++
				}
			}
			if mine && others == 0 {
				return ErrLastOrgOwner
			}
		}
		return deactivate(tx)
	})
}

// SoleOwnedLiveOrganizations: các tổ chức còn sống mà userID là chủ tổ chức đang hiệu lực DUY NHẤT (chỉ đọc, không khoá).
func (r *UserOrganizationRoleRepository) SoleOwnedLiveOrganizations(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	err := r.db.WithContext(ctx).Raw(`SELECT o.id FROM organizations o
WHERE o.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM (`+activeOrgOwnersSQL+`) mine WHERE mine.user_id = ?)
  AND NOT EXISTS (SELECT 1 FROM (`+activeOrgOwnersSQL+`) other WHERE other.user_id <> ?)`,
		gorm.Expr("o.id"), userID, gorm.Expr("o.id"), userID).Scan(&ids).Error
	return ids, err
}

// FindActiveInActiveOrganization: bản gán active của userID trong orgID, CHỈ khi tổ chức còn hoạt động (chưa xoá mềm,
// status = active), trong MỘT câu truy vấn (join organizations). PermissionChecker dùng để tính quyền org role (GD0 L1).
func (r *UserOrganizationRoleRepository) FindActiveInActiveOrganization(ctx context.Context, userID, orgID uuid.UUID) ([]model.UserOrganizationRole, error) {
	var out []model.UserOrganizationRole
	err := r.db.WithContext(ctx).
		Joins("JOIN organizations o ON o.id = user_organization_roles.organization_id AND o.deleted_at IS NULL AND o.status = ?", model.OrganizationStatusActive).
		Where("user_organization_roles.user_id = ? AND user_organization_roles.organization_id = ? AND user_organization_roles.status = ?",
			userID, orgID, model.UserOrgRoleStatusActive).
		Find(&out).Error
	return out, err
}
